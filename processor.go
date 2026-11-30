package verification

import (
	"context"
	"time"

	"github.com/lambdawalker/go.apexfission.aws.email-verification/config"
	"github.com/lambdawalker/go.apexfission.aws.email-verification/storage"
)

// Processor operates on existing transactions without receiving proof-generation
// keys. It cannot start or confirm verification. Workers receive only the external
// capabilities required by their fixed task.
type Processor struct{ service *Service }

func NewProcessor(s storage.Store, c config.Config, now func() time.Time) (*Processor, error) {
	if err := c.Validate(); err != nil {
		return nil, err
	}
	if s == nil || now == nil {
		return nil, ErrInvalid
	}
	return &Processor{service: &Service{store: s, cfg: c, now: now}}, nil
}

func (p *Processor) Lookup(ctx context.Context, request Request) (Transaction, error) {
	return p.service.Lookup(ctx, request)
}
func (p *Processor) SendMail(ctx context.Context, host, operation string, protector Protector, mailer Mailer) error {
	return p.service.SendMail(ctx, host, operation, protector, mailer)
}
func (p *Processor) Issue(ctx context.Context, host, operation, issuer string, signer Signer) (string, error) {
	return p.service.Issue(ctx, host, operation, issuer, signer)
}
func (p *Processor) Deliver(ctx context.Context, host, operation, issuer string, application *Host, trust Trust) error {
	return p.service.Deliver(ctx, host, operation, issuer, application, trust)
}
func (p *Processor) PurgeEmailSecrets(ctx context.Context, host, operation string) error {
	return p.service.PurgeEmailSecrets(ctx, host, operation)
}
