package server_test

import (
	"io/fs"
	"os"
	"strings"
	"testing"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"

	authv1 "github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/gen/proto/giftlist/auth/v1"
	familyv1 "github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/gen/proto/giftlist/family/v1"
	optionsv1 "github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/gen/proto/giftlist/options/v1"
)

// Referencing a package registers its descriptors. healthv1 and optionsv1 are
// linked through server and the extensions below.
var (
	_ = authv1.File_giftlist_auth_v1_auth_proto
	_ = familyv1.File_giftlist_family_v1_family_proto
)

// The tests below see only the descriptors that this test binary links. A proto
// file whose package nobody imports would pass them unchecked, so every file of
// the module must be registered.
func TestContract_02AC08_EveryProtoFileIsChecked(t *testing.T) {
	var files int
	err := fs.WalkDir(os.DirFS("../../proto"), ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".proto") {
			return err
		}
		files++
		if _, findErr := protoregistry.GlobalFiles.FindFileByPath(path); findErr != nil {
			t.Errorf("%s is not linked into this test: import its generated package here", path)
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

// methods returns every RPC of the giftlist.* packages.
func methods(t *testing.T) []protoreflect.MethodDescriptor {
	t.Helper()
	var out []protoreflect.MethodDescriptor
	protoregistry.GlobalFiles.RangeFiles(func(fd protoreflect.FileDescriptor) bool {
		if !strings.HasPrefix(string(fd.Package()), "giftlist.") {
			return true
		}
		for i := range fd.Services().Len() {
			ms := fd.Services().Get(i).Methods()
			for j := range ms.Len() {
				out = append(out, ms.Get(j))
			}
		}
		return true
	})
	// HealthService.Check and the three of AuthService, at least.
	if len(out) < 4 {
		t.Fatalf("found %d methods, want at least 4 (the test would pass vacuously)", len(out))
	}
	return out
}

func access(m protoreflect.MethodDescriptor) optionsv1.Access {
	v, _ := proto.GetExtension(m.Options(), optionsv1.E_Access).(optionsv1.Access)
	return v
}

func TestContract_02AC08_EveryMethodDeclaresItsAccess(t *testing.T) {
	for _, m := range methods(t) {
		if access(m) == optionsv1.Access_ACCESS_UNSPECIFIED {
			t.Errorf("%s declares no access", m.FullName())
		}
	}
}

// Spec 02, RPCs: what a session method takes and returns is AUDIENCE_OWNER, so
// that no claim data can be added to it; a public method's is AUDIENCE_PUBLIC.
// The rule is for the auth and family services; later services choose.
func TestContract_02AC08_AudienceFollowsAccess(t *testing.T) {
	for _, m := range methods(t) {
		pkg := string(m.ParentFile().Package())
		if pkg != "giftlist.auth.v1" && pkg != "giftlist.family.v1" {
			continue
		}
		want := optionsv1.Audience_AUDIENCE_OWNER
		if access(m) == optionsv1.Access_ACCESS_PUBLIC {
			want = optionsv1.Audience_AUDIENCE_PUBLIC
		}
		for _, md := range []protoreflect.MessageDescriptor{m.Input(), m.Output()} {
			if got := proto.GetExtension(md.Options(), optionsv1.E_Audience); got != want {
				t.Errorf("%s: %s audience = %v, want %v", m.Name(), md.Name(), got, want)
			}
		}
	}
}
