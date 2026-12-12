package transport

import "context"

type peerKey struct{}

// WithPeer guarda la dirección del cliente en el contexto de la consulta.
func WithPeer(ctx context.Context, peer string) context.Context {
	return context.WithValue(ctx, peerKey{}, peer)
}

// PeerFromContext devuelve la dirección del cliente, si se conoce.
func PeerFromContext(ctx context.Context) string {
	if v, ok := ctx.Value(peerKey{}).(string); ok {
		return v
	}
	return ""
}
