package transport

import (
	"context"
	"encoding/base32"
	"errors"
	"fmt"
	"math/rand"
	"net"
	"strings"
	"time"

	"golang.org/x/net/dns/dnsmessage"
)

const (
	// LabelPrefix marca las consultas de zdl.
	LabelPrefix = "_zdl"
	// maxNameLen es el límite de un nombre DNS completo.
	maxNameLen = 253
	// maxLabelLen es el límite de una etiqueta DNS.
	maxLabelLen = 63
	// readBuffer es el tamaño del búfer de lectura UDP.
	readBuffer = 4096
)

var b32 = base32.StdEncoding.WithPadding(base32.NoPadding)

// EncodeName convierte una carga en un nombre DNS bajo el dominio.
func EncodeName(domain string, payload []byte) (string, error) {
	domain = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(domain)), ".")
	if domain == "" {
		return "", errors.New("transport: empty domain")
	}
	encoded := strings.ToLower(b32.EncodeToString(payload))

	var labels []string
	labels = append(labels, LabelPrefix)
	for i := 0; i < len(encoded); i += maxLabelLen {
		end := i + maxLabelLen
		if end > len(encoded) {
			end = len(encoded)
		}
		labels = append(labels, encoded[i:end])
	}
	labels = append(labels, strings.Split(domain, ".")...)

	name := strings.Join(labels, ".") + "."
	if len(name) > maxNameLen {
		return "", fmt.Errorf("%w: %d bytes do not fit a DNS name", ErrTooLarge, len(payload))
	}
	return name, nil
}

// DecodeName recupera la carga de un nombre DNS.
func DecodeName(domain, name string) ([]byte, error) {
	domain = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(domain)), ".")
	name = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(name)), ".")

	labels := strings.Split(name, ".")
	if len(labels) < 2 || labels[0] != LabelPrefix {
		return nil, errors.New("transport: not a zdl query")
	}
	body := labels[1:]
	if domain != "" {
		domLabels := strings.Split(domain, ".")
		if len(body) < len(domLabels) {
			return nil, errors.New("transport: wrong domain")
		}
		tail := body[len(body)-len(domLabels):]
		if strings.Join(tail, ".") != domain {
			return nil, errors.New("transport: wrong domain")
		}
		body = body[:len(body)-len(domLabels)]
	}
	joined := strings.ToUpper(strings.Join(body, ""))
	return b32.DecodeString(joined)
}

// DNS es el transporte del cliente sobre consultas TXT.
type DNS struct {
	domain   string
	resolver string
	timeout  time.Duration
}

// NewDNS crea el transporte DNS del cliente. Si resolver está vacío se usa
// domain:53, resolviendo el nombre con el sistema.
func NewDNS(domain, resolver string) *DNS {
	if resolver == "" {
		resolver = net.JoinHostPort(domain, "53")
	}
	return &DNS{domain: domain, resolver: resolver, timeout: 4 * time.Second}
}

// Name devuelve "dns".
func (d *DNS) Name() string { return "dns" }

// Close no tiene nada que cerrar.
func (d *DNS) Close() error { return nil }

// Exchange manda una consulta TXT y devuelve lo que trae la respuesta.
func (d *DNS) Exchange(ctx context.Context, req []byte) ([]byte, error) {
	name, err := EncodeName(d.domain, req)
	if err != nil {
		return nil, err
	}
	query, err := buildQuery(name)
	if err != nil {
		return nil, err
	}

	deadline := time.Now().Add(d.timeout)
	ctx, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()

	var dialer net.Dialer
	conn, err := dialer.DialContext(ctx, "udp", d.resolver)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrNoResponse, err)
	}
	defer conn.Close()

	if dl, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(dl)
	}
	if _, err := conn.Write(query); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrNoResponse, err)
	}

	buf := make([]byte, readBuffer)
	n, err := conn.Read(buf)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrNoResponse, err)
	}
	payload, err := parseTXTAnswer(buf[:n])
	if err != nil {
		return nil, err
	}
	if len(payload) == 0 {
		return nil, ErrNoResponse
	}
	return payload, nil
}

func buildQuery(name string) ([]byte, error) {
	qname, err := dnsmessage.NewName(name)
	if err != nil {
		return nil, err
	}
	var b dnsmessage.Builder
	b = dnsmessage.NewBuilder(nil, dnsmessage.Header{
		ID:               uint16(rand.Intn(1 << 16)),
		RecursionDesired: true,
	})
	b.StartQuestions()
	if err := b.Question(dnsmessage.Question{Name: qname, Type: dnsmessage.TypeTXT, Class: dnsmessage.ClassINET}); err != nil {
		return nil, err
	}
	return b.Finish()
}

func parseTXTAnswer(buf []byte) ([]byte, error) {
	var p dnsmessage.Parser
	hdr, err := p.Start(buf)
	if err != nil {
		return nil, fmt.Errorf("%w: bad DNS packet", ErrNoResponse)
	}
	_ = hdr
	if err := p.SkipAllQuestions(); err != nil {
		return nil, fmt.Errorf("%w: bad DNS packet", ErrNoResponse)
	}
	var out []byte
	for {
		ans, err := p.Answer()
		if err != nil {
			break
		}
		if body, ok := ans.Body.(*dnsmessage.TXTResource); ok {
			for _, s := range body.TXT {
				out = append(out, []byte(s)...)
			}
		}
	}
	return out, nil
}

// ServeUDP escucha consultas TXT y las pasa al Handler.
func ServeUDP(ctx context.Context, addr, domain string, handler Handler) error {
	pc, err := net.ListenPacket("udp", addr)
	if err != nil {
		return err
	}
	defer pc.Close()

	go func() {
		<-ctx.Done()
		_ = pc.Close()
	}()

	buf := make([]byte, readBuffer)
	for {
		n, raddr, err := pc.ReadFrom(buf)
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		packet := append([]byte(nil), buf[:n]...)
		go handleUDP(pc, domain, handler, packet, raddr)
	}
}

func handleUDP(pc net.PacketConn, domain string, handler Handler, packet []byte, raddr net.Addr) {
	resp, id, question, err := serveQuery(pc, domain, handler, packet)
	if err != nil || resp == nil {
		return
	}
	reply, err := buildTXTReply(id, question, resp)
	if err != nil {
		return
	}
	_ = pc.SetWriteDeadline(time.Now().Add(3 * time.Second))
	_, _ = pc.WriteTo(reply, raddr)
}

func serveQuery(pc net.PacketConn, domain string, handler Handler, packet []byte) ([]byte, uint16, dnsmessage.Question, error) {
	var p dnsmessage.Parser
	hdr, err := p.Start(packet)
	if err != nil {
		return nil, 0, dnsmessage.Question{}, err
	}
	q, err := p.Question()
	if err != nil {
		return nil, 0, dnsmessage.Question{}, err
	}
	if q.Type != dnsmessage.TypeTXT {
		return nil, hdr.ID, q, errNoHandler
	}
	payload, err := DecodeName(domain, q.Name.String())
	if err != nil {
		return nil, hdr.ID, q, err
	}

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	out, err := handler(ctx, payload)
	if err != nil {
		return nil, hdr.ID, q, err
	}
	if len(out) == 0 {
		return nil, hdr.ID, q, errNoHandler
	}
	return out, hdr.ID, q, nil
}

var errNoHandler = errors.New("transport: no reply")

func buildTXTReply(id uint16, question dnsmessage.Question, payload []byte) ([]byte, error) {
	var b dnsmessage.Builder
	b = dnsmessage.NewBuilder(nil, dnsmessage.Header{
		ID:            id,
		Response:      true,
		Authoritative: true,
	})
	b.StartQuestions()
	if err := b.Question(question); err != nil {
		return nil, err
	}
	b.StartAnswers()

	const chunk = 255
	var strs []string
	for i := 0; i < len(payload); i += chunk {
		end := i + chunk
		if end > len(payload) {
			end = len(payload)
		}
		strs = append(strs, string(payload[i:end]))
	}
	if len(strs) == 0 {
		strs = append(strs, "")
	}
	h := dnsmessage.ResourceHeader{
		Name:  question.Name,
		Type:  dnsmessage.TypeTXT,
		Class: dnsmessage.ClassINET,
		TTL:   0,
	}
	if err := b.TXTResource(h, dnsmessage.TXTResource{TXT: strs}); err != nil {
		return nil, err
	}
	msg, err := b.Finish()
	if err != nil {
		return nil, err
	}
	return msg, nil
}
