package contractguard_test

import (
	"io/fs"
	"os"
	"strings"
	"testing"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoregistry"

	"github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/contractguard"
	_ "github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/gen/proto/giftlist/auth/v1"
	_ "github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/gen/proto/giftlist/family/v1"
	healthv1 "github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/gen/proto/giftlist/health/v1"
	optionsv1 "github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/gen/proto/giftlist/options/v1"
)

// The generated packages register their descriptors in protoregistry.GlobalFiles
// when imported; healthv1 is referenced below, optionsv1 reads the options. The
// guard only walks what is imported here, so the test below fails for a .proto
// file that is not.

func TestContractGuard_AC12_EveryProtoFileIsWalked(t *testing.T) {
	var files int
	err := fs.WalkDir(os.DirFS("../../proto"), ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".proto") {
			return err
		}
		files++
		if _, findErr := protoregistry.GlobalFiles.FindFileByPath(path); findErr != nil {
			t.Errorf("%s is not walked by the guard: import its generated package here", path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if files == 0 {
		t.Fatal("found no .proto file")
	}
}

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
