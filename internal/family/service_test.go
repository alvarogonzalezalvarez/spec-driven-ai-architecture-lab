package family_test

import (
	"slices"
	"testing"

	"google.golang.org/protobuf/reflect/protoreflect"

	familyv1 "github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/gen/proto/giftlist/family/v1"
)

// An address, a time or a sign of activity cannot be added to what members see
// of each other without changing this list.
func TestFamily_02AC64_AMemberIsAnIDANameAndARole(t *testing.T) {
	fields := func(m protoreflect.ProtoMessage) []string {
		all := m.ProtoReflect().Descriptor().Fields()
		var out []string
		for i := range all.Len() {
			out = append(out, string(all.Get(i).Name()))
		}
		return out
	}
	if got := fields(&familyv1.Member{}); !slices.Equal(got, []string{"member_id", "display_name", "role"}) {
		t.Errorf("Member = %v", got)
	}
	// The family is the session's: the request cannot name one.
	if got := fields(&familyv1.ListMembersRequest{}); len(got) != 0 {
		t.Errorf("ListMembersRequest = %v", got)
	}
	if got := fields(&familyv1.ListMembersResponse{}); !slices.Equal(got, []string{"members"}) {
		t.Errorf("ListMembersResponse = %v", got)
	}
}
