package verificationapi

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"encoding/json"
	"strings"
	"testing"
	"time"

	v "github.com/lambdawalker/go.apexfission.aws.email-verification"
	"github.com/lambdawalker/go.apexfission.aws.email-verification/config"
	"github.com/lambdawalker/go.apexfission.aws.email-verification/storage"
	"github.com/lambdawalker/go.apexfission.aws.email-verification/worker"
)

type mailbox struct {
	proof   v.Proofs
	address string
	calls   int
}

func (m *mailbox) Send(_ context.Context, address string, p v.Proofs) error {
	m.address = address
	m.proof = p
	m.calls++
	return nil
}

type fixture struct {
	onVerified     v.VerifiedHandler
	app            *application
	workers        map[worker.Task]*worker.Worker
	source         worker.Source
	mail           *mailbox
	host, verifier *storage.Memory
	secret         string
	input          Input
	now            time.Time
	key            *ecdsa.PrivateKey
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	f := &fixture{host: storage.NewMemory(), verifier: storage.NewMemory(), mail: &mailbox{}, now: time.Now().UTC().Truncate(time.Second)}
	f.secret, _ = v.ID()
	op, _ := v.ID()
	f.key, _ = ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	f.input = Input{Action: "start", Operation: op, Email: "test@example.com", Challenge: v.Challenge(f.secret), AuthorizedAt: f.now}
	f.restart(t)
	return f
}
func (f *fixture) restart(t *testing.T) {
	t.Helper()
	policy := config.Defaults()
	clock := func() time.Time { return f.now }
	host, e := v.NewHost(f.host, policy, clock)
	if e != nil {
		t.Fatal(e)
	}
	svc, e := v.NewService(f.verifier, policy, clock, []byte(strings.Repeat("h", 32)))
	if e != nil {
		t.Fatal(e)
	}
	protector, _ := v.NewAESProtector([]byte(strings.Repeat("e", 32)))
	f.app = &application{Host: host, Service: svc, Store: f.host, Protector: protector, Policy: policy, HostID: "test", Now: clock}
	trust := func(context.Context) (v.Trust, error) {
		return pinnedTrust{"test-issuer", "test-key", v.KeyTrust{Public: &f.key.PublicKey, State: "active", SigningFrom: f.now.Add(-time.Hour), SigningUntil: f.now.Add(time.Hour), AcceptUntil: f.now.Add(time.Hour), CheckedAt: f.now}}, nil
	}
	if f.source == nil {
		f.source = &pages{}
	}
	processor, err := v.NewProcessor(f.verifier, policy, clock)
	if err != nil {
		t.Fatal(err)
	}
	f.workers = map[worker.Task]*worker.Worker{}
	for _, task := range []worker.Task{worker.Email, worker.Signing, worker.Acceptance, worker.Cleanup} {
		settings := worker.Settings{Task: task, Service: processor, Source: f.source, CursorStore: f.verifier, HostID: "test", Issuer: "test-issuer", Policy: policy, Now: clock}
		switch task {
		case worker.Email:
			settings.Protector, settings.Mailer = protector, f.mail
		case worker.Signing:
			settings.Signer = v.LocalSigner{ID: "test-key", Key: f.key}
		case worker.Acceptance:
			settings.Deliver = worker.InProcess(processor, host.WithVerifiedHandler(f.onVerified), "test-issuer", trust)
		}
		f.workers[task], err = worker.New(settings)
		if err != nil {
			t.Fatal(err)
		}
	}

}
func (f *fixture) tx(t *testing.T) v.Transaction {
	t.Helper()
	r, e := f.app.request(context.Background(), f.input.Operation)
	if e != nil {
		t.Fatal(e)
	}
	tx, e := f.app.Service.Lookup(context.Background(), r)
	if e != nil {
		t.Fatal(e)
	}
	return tx
}
func TestEndToEndAcrossRestarts(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	out, e := f.app.Handle(ctx, f.input)
	if e != nil || out.Code != "" {
		t.Fatalf("start: %+v %v", out, e)
	}
	first := f.tx(t)
	f.restart(t)
	again, _ := f.app.Handle(ctx, f.input)
	if again.Code != "" || f.tx(t).ID != first.ID {
		t.Fatal("retry recreated transaction")
	}
	if e = f.step(ctx, f.tx(t)); e != nil {
		t.Fatal(e)
	}
	if f.mail.calls != 1 || len(f.mail.proof.Code) != 6 {
		t.Fatal("mail not delivered")
	}
	raw, _ := json.Marshal(out)
	if strings.Contains(string(raw), f.secret) || strings.Contains(string(raw), f.mail.proof.Code) || strings.Contains(string(raw), "Assertion") {
		t.Fatal("secret leaked")
	}
	f.restart(t)
	confirmed, _ := f.app.Handle(ctx, Input{Action: "confirm", Operation: f.input.Operation, Secret: f.secret, Code: f.mail.proof.Code})
	if confirmed.Code != "" {
		t.Fatal(confirmed)
	}
	if e = f.step(ctx, f.tx(t)); e != nil {
		t.Fatal(e)
	}
	f.restart(t)
	if e = f.step(ctx, f.tx(t)); e != nil {
		t.Fatal(e)
	}
	status, _ := f.app.Handle(ctx, Input{Action: "status", Operation: f.input.Operation})
	if !status.Accepted || status.State != "acknowledged" {
		t.Fatal(status)
	}
	if e = f.step(ctx, f.tx(t)); e != nil {
		t.Fatal(e)
	}
	if f.mail.calls != 1 {
		t.Fatal("duplicate email after acknowledgment")
	}
}
func TestConflictsMissingStateAndExpiredStarts(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	f.app.Handle(ctx, f.input)
	changed := f.input
	changed.Challenge = v.Challenge("different")
	out, _ := f.app.Handle(ctx, changed)
	if out.Code != "invalid" {
		t.Fatal(out)
	}
	// Lose only verifier data after dispatch: the durable host blocks recreation.
	f.verifier = storage.NewMemory()
	f.restart(t)
	out, _ = f.app.Handle(ctx, f.input)
	if out.Code != "unresolved" {
		t.Fatal(out)
	}
	f = newFixture(t)
	f.now = f.now.Add(6 * time.Minute)
	out, _ = f.app.Handle(ctx, f.input)
	if out.Code != "expired" {
		t.Fatal(out)
	}
}

type pages struct{ cursors []string }

func (p *pages) Scan(_ context.Context, c string) ([]v.Transaction, string, error) {
	p.cursors = append(p.cursors, c)
	if c == "" {
		return nil, "next-page", nil
	}
	return nil, "next-page", nil
}
func TestWorkerCursorSurvivesRestart(t *testing.T) {
	f := newFixture(t)
	p := &pages{}
	f.source = p
	f.restart(t)
	if e := f.workers[worker.Email].Tick(context.Background()); e != nil {
		t.Fatal(e)
	}
	f.restart(t)
	f.source = p
	f.restart(t)
	if e := f.workers[worker.Email].Tick(context.Background()); e != nil {
		t.Fatal(e)
	}
	if len(p.cursors) != 40 || p.cursors[20] != "next-page" {
		t.Fatal(p.cursors)
	}
}
func TestPerRequestRecipient(t *testing.T) {
	f := newFixture(t)
	ctx := t.Context()
	for _, bad := range []string{"", "invalid", "Tester <tester@example.com>", "a@example.com,b@example.com", "a@example.com\r\nBcc: b@example.com"} {
		in := f.input
		in.Email = bad
		if out, err := f.app.Handle(ctx, in); err != nil || out.Code != "invalid" {
			t.Fatalf("invalid address accepted: %+v %v", out, err)
		}
	}
	for _, email := range []string{"one+demo@example.com", "another@example.org"} {
		f.input.Operation, _ = v.ID()
		f.input.Email = email
		if out, err := f.app.Handle(ctx, f.input); err != nil || out.Code != "" {
			t.Fatalf("start: %+v %v", out, err)
		}
		f.step(ctx, f.tx(t))
		if f.mail.address != email {
			t.Fatalf("sent to %q, want %q", f.mail.address, email)
		}
	}
}

func TestRecipientBindingAndClientProofRequired(t *testing.T) {
	f := newFixture(t)
	in := f.input
	f.app.Handle(context.Background(), f.input)
	in.Email = "other@example.com"
	out, _ := f.app.Handle(context.Background(), in)
	if out.Code != "invalid" {
		t.Fatal(out)
	}
	f.app.Handle(context.Background(), f.input)
	f.step(context.Background(), f.tx(t))
	out, _ = f.app.Handle(context.Background(), Input{Action: "confirm", Operation: in.Operation, Code: f.mail.proof.Code})
	if out.Code != "invalid" {
		t.Fatal("code alone confirmed")
	}
}

func TestMissingHostOperationIsNeverRecreated(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	out, _ := f.app.Handle(ctx, f.input)
	if out.Code != "" {
		t.Fatal(out)
	}
	// Keep the durable request and dispatch marker but lose host operation data.
	empty := storage.NewMemory()
	f.app.Host, _ = v.NewHost(empty, f.app.Policy, f.app.Now)
	out, _ = f.app.Handle(ctx, f.input)
	if out.Code != "unresolved" {
		t.Fatal(out)
	}
	if _, e := f.app.Host.ProgressForHost(ctx, f.app.HostID, f.input.Operation); e != storage.ErrMissing {
		t.Fatal("host operation was recreated")
	}
}

type pinnedTrust struct {
	issuer, id string
	key        v.KeyTrust
}

func (p pinnedTrust) Resolve(_ context.Context, issuer, id string) (v.KeyTrust, error) {
	if issuer != p.issuer || id != p.id {
		return v.KeyTrust{}, v.ErrInvalid
	}
	return p.key, nil
}
func TestAPIRejectsWorkerInvocations(t *testing.T) {
	f := newFixture(t)
	out, err := f.app.Handle(context.Background(), Input{Action: "tick"})
	if err != nil || out.Code != "invalid" {
		t.Fatalf("API accepted worker event: %+v %v", out, err)
	}
}

func TestWorkerFailureDoesNotAcknowledgeEvidence(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	f.app.Handle(ctx, f.input)
	f.step(ctx, f.tx(t))
	f.app.Handle(ctx, Input{Action: "confirm", Operation: f.input.Operation, Secret: f.secret, Code: f.mail.proof.Code})
	f.step(ctx, f.tx(t))
	// Simulate the application denying this operation before worker acceptance.
	if err := f.app.Host.Block(ctx, f.app.HostID, f.input.Operation); err != nil {
		t.Fatal(err)
	}
	if err := f.step(ctx, f.tx(t)); err == nil {
		t.Fatal("blocked operation accepted")
	}
	if tx := f.tx(t); tx.State != "ready" || tx.Assertion == "" {
		t.Fatal("lost pending evidence after failed acceptance")
	}
}
func TestWorkerRejectsAPIEventsAndCrossHostWork(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	for _, raw := range []string{`{"action":"start"}`, `{"action":"tick","operation":"client-input"}`, `{"version":"2.0","body":"{}"}`} {
		if _, err := f.workers[worker.Email].Handle(ctx, json.RawMessage(raw)); err == nil {
			t.Fatal("worker accepted API event")
		}
	}
	f.app.Handle(ctx, f.input)
	tx := f.tx(t)
	tx.Request.Host = "another-host"
	if err := f.step(ctx, tx); err != v.ErrInvalid || f.mail.calls != 0 {
		t.Fatal("worker crossed host boundary")
	}
}

// Simulate independent schedules against the same observed transaction. Every
// worker sees only its own phase, just as separately deployed Lambdas would.
func (f *fixture) step(ctx context.Context, tx v.Transaction) error {
	for _, task := range []worker.Task{worker.Email, worker.Signing, worker.Acceptance, worker.Cleanup} {
		if err := f.workers[task].Step(ctx, tx); err != nil {
			return err
		}
	}
	return nil
}

// Status must work with no proof service or write-capable storage.
type readOnlyStore struct {
	storage.Store
	t *testing.T
}

func (s readOnlyStore) CompareAndSwap(context.Context, string, uint64, []byte) error {
	s.t.Fatal("status attempted a write")
	return v.ErrInvalid
}

func TestStatusUsesOnlySecretFreeReads(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	if out, err := f.app.Handle(ctx, f.input); err != nil || out.Code != "" {
		t.Fatalf("start: %+v %v", out, err)
	}
	hostStore := readOnlyStore{Store: f.host, t: t}
	reader, err := v.NewProcessor(readOnlyStore{Store: f.verifier, t: t}, f.app.Policy, f.app.Now)
	if err != nil {
		t.Fatal(err)
	}
	host, err := v.NewHost(hostStore, f.app.Policy, f.app.Now)
	if err != nil {
		t.Fatal(err)
	}
	status := &application{Reader: reader, Host: host, Store: hostStore, HostID: f.app.HostID, Now: f.app.Now}
	out, err := status.Handle(ctx, Input{Action: "status", Operation: f.input.Operation})
	if err != nil || out.Code != "" || out.State != "pending" || out.Accepted {
		t.Fatalf("status: %+v %v", out, err)
	}
}

func TestVerifiedCallbackRetriesAfterDurableAcceptance(t *testing.T) {
	f := newFixture(t)
	ctx := t.Context()
	var calls []v.VerifiedResult
	f.onVerified = func(ctx context.Context, r v.VerifiedResult) error {
		progress, err := f.app.Host.ProgressForHost(ctx, "test", f.input.Operation)
		if err != nil || !progress.Accepted || !progress.WorkPending {
			t.Fatal("callback before acceptance", progress, err)
		}
		calls = append(calls, r)
		if len(calls) == 1 {
			return context.DeadlineExceeded
		}
		return nil
	}
	f.restart(t)
	if out, err := f.app.Handle(ctx, f.input); err != nil || out.Code != "" {
		t.Fatal(out, err)
	}
	if err := f.step(ctx, f.tx(t)); err != nil {
		t.Fatal(err)
	}
	if out, err := f.app.Handle(ctx, Input{Action: "confirm", Operation: f.input.Operation, Secret: f.secret, Code: f.mail.proof.Code}); err != nil || out.Code != "" {
		t.Fatal(out, err)
	}
	if err := f.step(ctx, f.tx(t)); err != nil {
		t.Fatal(err)
	}
	if err := f.step(ctx, f.tx(t)); err != context.DeadlineExceeded {
		t.Fatal(err)
	}
	tx := f.tx(t)
	if tx.State != "ready" || len(calls) != 1 || calls[0].AssertionID != tx.AssertionID || calls[0].Email != f.input.Email {
		t.Fatal("lost original evidence")
	}
	f.now = tx.DeliveryNext
	f.restart(t)
	if err := f.step(ctx, f.tx(t)); err != nil {
		t.Fatal(err)
	}
	progress, err := f.app.Host.ProgressForHost(ctx, "test", f.input.Operation)
	if err != nil || progress.WorkPending || len(calls) != 2 || calls[1] != calls[0] || f.tx(t).State != "acknowledged" {
		t.Fatal(progress, err)
	}
}
