package worker

import (
	"context"
	"strings"
	"testing"
	"time"

	v "github.com/lambdawalker/go.apexfission.aws.email-verification"
	"github.com/lambdawalker/go.apexfission.aws.email-verification/config"
	"github.com/lambdawalker/go.apexfission.aws.email-verification/storage"
)

type emptySource struct{}

func (emptySource) Scan(context.Context, string) ([]v.Transaction, string, error) {
	return nil, "", nil
}

type noMail struct{}

func (noMail) Send(context.Context, string, v.Proofs) error { return nil }

func TestWorkerRequiresExplicitResponsibility(t *testing.T) {
	db := storage.NewMemory()
	service, err := v.NewService(db, config.Defaults(), time.Now, []byte(strings.Repeat("h", 32)))
	if err != nil {
		t.Fatal(err)
	}
	protector, err := v.NewAESProtector([]byte(strings.Repeat("e", 32)))
	if err != nil {
		t.Fatal(err)
	}
	_, err = New(Settings{Service: service, Protector: protector, Mailer: noMail{}, Signer: v.LocalSigner{}, Deliver: func(context.Context, v.Transaction) error { return nil }, Source: emptySource{}, CursorStore: db, HostID: "host", Issuer: "issuer", Policy: config.Defaults()})
	if err == nil {
		t.Fatal("combined worker without an explicit responsibility was accepted")
	}
}

type taskService struct{ calls []string }

func (s *taskService) SendMail(context.Context, string, string, v.Protector, v.Mailer) error {
	s.calls = append(s.calls, "email")
	return nil
}
func (s *taskService) Issue(context.Context, string, string, string, v.Signer) (string, error) {
	s.calls = append(s.calls, "signing")
	return "", nil
}
func (s *taskService) PurgeEmailSecrets(context.Context, string, string) error {
	s.calls = append(s.calls, "cleanup")
	return nil
}

func TestEachWorkerProcessesOnlyItsResponsibility(t *testing.T) {
	now := time.Now()
	policy := config.Defaults()
	for _, task := range []Task{Email, Signing, Acceptance, Cleanup} {
		t.Run(string(task), func(t *testing.T) {
			service := &taskService{}
			settings := Settings{Task: task, Service: service, Source: emptySource{}, CursorStore: storage.NewMemory(), HostID: "host", Issuer: "issuer", Policy: policy, Now: func() time.Time { return now }}
			switch task {
			case Email:
				settings.Protector, _ = v.NewAESProtector([]byte(strings.Repeat("e", 32)))
				settings.Mailer = noMail{}
			case Signing:
				settings.Signer = v.LocalSigner{}
			case Acceptance:
				settings.Deliver = func(context.Context, v.Transaction) error {
					service.calls = append(service.calls, "acceptance")
					return nil
				}
			}
			w, err := New(settings)
			if err != nil {
				t.Fatal(err)
			}
			for _, tx := range []v.Transaction{
				{Request: v.Request{Host: "host"}, State: "pending", Policy: policy, ProofDeadline: now.Add(time.Hour)},
				{Request: v.Request{Host: "host"}, State: "confirmed", Policy: policy},
				{Request: v.Request{Host: "host"}, State: "ready", Policy: policy},
				{Request: v.Request{Host: "host"}, State: "pending", Policy: policy, ProofDeadline: now.Add(-time.Hour), CodeHash: "expired"},
			} {
				if err := w.Step(context.Background(), tx); err != nil {
					t.Fatal(err)
				}
			}
			if len(service.calls) != 1 || service.calls[0] != string(task) {
				t.Fatalf("%s performed other work: %v", task, service.calls)
			}
			for _, event := range []string{`{"action":"signing"}`, `{"action":"tick","task":"cleanup"}`, `{"action":"start"}`} {
				if _, err := w.Handle(context.Background(), []byte(event)); err == nil {
					t.Fatal("event selected another responsibility")
				}
			}
		})
	}
}

type onePage struct{ cursors []string }

func (s *onePage) Scan(_ context.Context, cursor string) ([]v.Transaction, string, error) {
	s.cursors = append(s.cursors, cursor)
	return nil, "next", nil
}

func TestTaskCursorsAreIndependentAndDurable(t *testing.T) {
	db := storage.NewMemory()
	source := &onePage{}
	service := &taskService{}
	makeWorker := func(task Task) *Worker {
		s := Settings{Task: task, Service: service, Source: source, CursorStore: db, HostID: "host", Issuer: "issuer", Policy: config.Defaults(), MaxPages: 1}
		if task == Signing {
			s.Signer = v.LocalSigner{}
		}
		w, err := New(s)
		if err != nil {
			t.Fatal(err)
		}
		return w
	}
	for _, task := range []Task{Signing, Cleanup, Signing, Cleanup} {
		if err := makeWorker(task).Tick(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	if strings.Join(source.cursors, ",") != ",,next,next" {
		t.Fatalf("tasks shared or lost a cursor: %v", source.cursors)
	}
}
