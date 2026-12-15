package protocol

import (
	"errors"
	"time"
)

// Tipos de mensaje de un trabajo de descarga.
const (
	// KindJobStart pide un trabajo nuevo o retoma uno empezado.
	KindJobStart Kind = 0x50
	// KindJobPlan devuelve el plan: partes, enlaces y estado.
	KindJobPlan Kind = 0x51
	// KindJobReport avisa de partes fallidas o de que el cliente terminó.
	KindJobReport Kind = 0x52
	// KindJobCancel cancela un trabajo.
	KindJobCancel Kind = 0x53
	// KindJobDone avisa de que el cliente tiene el archivo completo.
	KindJobDone Kind = 0x54
	// KindJobSession pide una sesión nueva de un método para bajar sus partes.
	KindJobSession Kind = 0x55
)

// Estados de un trabajo.
const (
	// JobPreparing: el servidor baja el archivo y sube las partes.
	JobPreparing = "preparando"
	// JobReady: todas las partes están publicadas.
	JobReady = "listo"
	// JobDownloading: el cliente está bajando las partes.
	JobDownloading = "bajando"
	// JobDone: el cliente terminó y el servidor borró las partes.
	JobDone = "completado"
	// JobCancelled: alguien canceló el trabajo.
	JobCancelled = "cancelado"
	// JobExpired: caducó sin terminar.
	JobExpired = "caducado"
	// JobFailed: no se pudo preparar.
	JobFailed = "fallido"
)

// Estados de una parte.
const (
	// PartPending: todavía no se publicó.
	PartPending = "pendiente"
	// PartReady: publicada y con enlace.
	PartReady = "lista"
	// PartGone: el método falló y se retiró.
	PartGone = "fallida"
)

// Errores del plan.
var (
	// ErrBadPlan indica un plan inválido.
	ErrBadPlan = errors.New("protocol: bad job plan")
)

// MethodSession es lo que el cliente necesita para bajar una parte sin
// volver a entrar en la página: la dirección base y la cookie de sesión.
type MethodSession struct {
	// Method es el nombre del método al que pertenece la sesión.
	Method string
	// Base es la dirección base de la página.
	Base string
	// Cookie es la cabecera Cookie completa, por ejemplo "OJSSID=...".
	Cookie string
	// Down indica que el servidor ya no puede abrir el método en este
	// trabajo. El cliente lo mira y deja de esperar por sus partes.
	Down bool
}

// JobPart es una parte del archivo en una página.
type JobPart struct {
	Index  int
	Offset int64
	Size   int64
	SHA256 string
	Method string
	URL    string
	State  string
}

// JobPlan es lo que el servidor manda al cliente para bajar el archivo.
type JobPlan struct {
	UID      string
	Name     string
	Hash     string
	State    string
	Message  string
	Revision int
	Size     int64
	PartSize int64
	Parts    []JobPart
	// Sessions lleva una sesión por método para bajar las partes directo.
	Sessions []MethodSession
}

// JobSessionRequest pide una sesión nueva de un método.
type JobSessionRequest struct {
	UID    string
	Method string
}

// JobStart pide un trabajo.
type JobStart struct {
	Link     string
	Resume   string
	Parallel int
}

// JobReport informa de partes fallidas y del final.
type JobReport struct {
	UID    string
	Failed []int
	Done   bool
}

// EncodeJobStart serializa la petición de trabajo.
func EncodeJobStart(s JobStart) ([]byte, error) {
	w := newWriter()
	w.str16(s.Link)
	w.str16(s.Resume)
	w.u16(uint16(s.Parallel))
	return w.message()
}

// DecodeJobStart lee la petición de trabajo.
func DecodeJobStart(b []byte) (JobStart, error) {
	var s JobStart
	r := newReader(b)
	s.Link = r.str16()
	s.Resume = r.str16()
	s.Parallel = int(r.u16())
	return s, r.err
}

// EncodeJobReport serializa el informe del cliente.
func EncodeJobReport(rep JobReport) ([]byte, error) {
	w := newWriter()
	w.str16(rep.UID)
	w.boolean(rep.Done)
	w.u16(uint16(len(rep.Failed)))
	for _, i := range rep.Failed {
		if i < 0 || i > 0xffff {
			return nil, ErrBadPlan
		}
		w.u16(uint16(i))
	}
	return w.message()
}

// DecodeJobReport lee el informe del cliente.
func DecodeJobReport(b []byte) (JobReport, error) {
	var rep JobReport
	r := newReader(b)
	rep.UID = r.str16()
	rep.Done = r.boolean()
	n := int(r.u16())
	for i := 0; i < n && r.err == nil; i++ {
		rep.Failed = append(rep.Failed, int(r.u16()))
	}
	return rep, r.err
}

// EncodeJobSessionRequest serializa la petición de sesión nueva.
func EncodeJobSessionRequest(r JobSessionRequest) ([]byte, error) {
	w := newWriter()
	w.str16(r.UID)
	w.str16(r.Method)
	return w.message()
}

// DecodeJobSessionRequest lee la petición de sesión nueva.
func DecodeJobSessionRequest(b []byte) (JobSessionRequest, error) {
	var r JobSessionRequest
	in := newReader(b)
	r.UID = in.str16()
	r.Method = in.str16()
	return r, in.err
}

// EncodeJobCancel serializa la cancelación.
func EncodeJobCancel(uid string) ([]byte, error) {
	w := newWriter()
	w.str16(uid)
	return w.message()
}

// DecodeJobCancel lee la cancelación.
func DecodeJobCancel(b []byte) (string, error) {
	r := newReader(b)
	uid := r.str16()
	return uid, r.err
}

// EncodeJobPlan serializa el plan completo.
func EncodeJobPlan(p JobPlan) ([]byte, error) {
	if len(p.Parts) > 0xffff {
		return nil, ErrBadPlan
	}
	w := newWriter()
	w.str16(p.UID)
	w.str16(p.Name)
	w.str16(p.Hash)
	w.str16(p.State)
	w.str16(p.Message)
	w.u64(uint64(p.Revision))
	w.u64(uint64(p.Size))
	w.u64(uint64(p.PartSize))
	w.u16(uint16(len(p.Parts)))
	for _, part := range p.Parts {
		w.u16(uint16(part.Index))
		w.u64(uint64(part.Offset))
		w.u64(uint64(part.Size))
		w.str16(part.SHA256)
		w.str16(part.Method)
		w.str16(part.URL)
		w.str16(part.State)
	}
	w.u16(uint16(len(p.Sessions)))
	for _, ses := range p.Sessions {
		w.str16(ses.Method)
		w.str16(ses.Base)
		w.str16(ses.Cookie)
		w.boolean(ses.Down)
	}
	return w.message()
}

// DecodeJobPlan lee el plan completo.
func DecodeJobPlan(b []byte) (JobPlan, error) {
	var p JobPlan
	r := newReader(b)
	p.UID = r.str16()
	p.Name = r.str16()
	p.Hash = r.str16()
	p.State = r.str16()
	p.Message = r.str16()
	p.Revision = int(r.u64())
	p.Size = int64(r.u64())
	p.PartSize = int64(r.u64())
	n := int(r.u16())
	if r.err != nil {
		return p, r.err
	}
	p.Parts = make([]JobPart, 0, n)
	for i := 0; i < n; i++ {
		var part JobPart
		part.Index = int(r.u16())
		part.Offset = int64(r.u64())
		part.Size = int64(r.u64())
		part.SHA256 = r.str16()
		part.Method = r.str16()
		part.URL = r.str16()
		part.State = r.str16()
		if r.err != nil {
			return p, r.err
		}
		p.Parts = append(p.Parts, part)
	}
	ns := int(r.u16())
	if r.err != nil {
		return p, r.err
	}
	p.Sessions = make([]MethodSession, 0, ns)
	for i := 0; i < ns; i++ {
		var ses MethodSession
		ses.Method = r.str16()
		ses.Base = r.str16()
		ses.Cookie = r.str16()
		ses.Down = r.boolean()
		if r.err != nil {
			return p, r.err
		}
		p.Sessions = append(p.Sessions, ses)
	}
	return p, nil
}

// JobExpiry es el tiempo sin actividad tras el cual un trabajo caduca.
const JobExpiry = 24 * time.Hour
