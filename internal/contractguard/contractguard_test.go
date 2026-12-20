package contractguard_test

import (
	"testing"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoregistry"

	"github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/contractguard"
	healthv1 "github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/gen/proto/giftlist/health/v1"
	optionsv1 "github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/gen/proto/giftlist/options/v1"
)

// The generated packages register their descriptors in protoregistry.GlobalFiles
// when imported; healthv1 is referenced below, optionsv1 reads the options.

func TestContractGuard_AC12_VisitsFilesAndReportsNoViolations(t *testing.T) {
	report := contractguard.Walk(protoregistry.GlobalFiles)

	if report.Files < 1 {
		t.Fatalf("walked %d giftlist files, want at least 1 (the guard would pass vacuously)", report.Files)
	}
	if len(report.Messages) < 1 {
		t.Fatal("walked no messages")
	}
	if violations := contractguard.Check(report); len(violations) != 0 {
		t.Fatalf("violations = %v, want none", violations)
	}
}

func TestContractGuard_AC12_HealthMessagesArePublic(t *testing.T) {
	want := map[string]bool{
		string((&healthv1.CheckRequest{}).ProtoReflect().Descriptor().FullName()):  false,
		string((&healthv1.CheckResponse{}).ProtoReflect().Descriptor().FullName()): false,
	}

	for _, md := range contractguard.Walk(protoregistry.GlobalFiles).Messages {
		name := string(md.FullName())
		if _, isHealth := want[name]; !isHealth {
			continue
		}
		got := proto.GetExtension(md.Options(), optionsv1.E_Audience)
		if got != optionsv1.Audience_AUDIENCE_PUBLIC {
			t.Errorf("%s audience = %v, want AUDIENCE_PUBLIC", name, got)
		}
		want[name] = true
	}
	for name, seen := range want {
		if !seen {
			t.Errorf("%s was not reached by the walk", name)
		}
	}
}
