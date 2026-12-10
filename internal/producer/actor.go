package producer

import "context"

type actorKey struct{}

// WithActor records who performs an operator action so audit entries name the signed-in user.
func WithActor(ctx context.Context, actor string) context.Context {
	return context.WithValue(ctx, actorKey{}, actor)
}

func (s *Service) actorOf(ctx context.Context) string {
	if actor, ok := ctx.Value(actorKey{}).(string); ok && actor != "" {
		return actor
	}
	return s.actor
}
