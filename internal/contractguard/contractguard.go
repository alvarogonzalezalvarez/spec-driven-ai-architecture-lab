// Package contractguard is the scaffold of the zero-leakage contract guard
// (ADR-004, layer 2). It walks every message of the giftlist.* proto files,
// transitively through fields, so that nested and shared submessages are seen.
//
// Only the hook exists today: Check returns no violations. The first claims
// spec fills it in (see Check).
package contractguard

import (
	"slices"
	"strings"

	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"
)

// ownPackagePrefix selects the files that belong to this product.
const ownPackagePrefix = "giftlist."

// Report is the result of walking a descriptor registry.
type Report struct {
	// Files is the number of giftlist.* proto files seen. A guard that saw
	// none would pass vacuously, so callers must assert it is positive.
	Files int
	// Messages holds every message reachable from those files, sorted by full
	// name: top-level, nested, and message types referenced by fields (even
	// from other packages, such as google.protobuf).
	Messages []protoreflect.MessageDescriptor
}

// Violation is one broken contract rule.
type Violation struct {
	Message protoreflect.FullName
	Reason  string
}

// Walk visits all giftlist.* files in files and every message reachable from
// them.
func Walk(files *protoregistry.Files) Report {
	var (
		report Report
		seen   = map[protoreflect.FullName]bool{}
		visit  func(protoreflect.MessageDescriptor)
	)
	visit = func(md protoreflect.MessageDescriptor) {
		if seen[md.FullName()] {
			return
		}
		seen[md.FullName()] = true
		report.Messages = append(report.Messages, md)
		for i := range md.Fields().Len() {
			if target := md.Fields().Get(i).Message(); target != nil {
				visit(target)
			}
		}
		for i := range md.Messages().Len() {
			visit(md.Messages().Get(i))
		}
	}

	files.RangeFiles(func(fd protoreflect.FileDescriptor) bool {
		if !strings.HasPrefix(string(fd.Package())+".", ownPackagePrefix) {
			return true
		}
		report.Files++
		for i := range fd.Messages().Len() {
			visit(fd.Messages().Get(i))
		}
		return true
	})

	slices.SortFunc(report.Messages, func(a, b protoreflect.MessageDescriptor) int {
		return strings.Compare(string(a.FullName()), string(b.FullName()))
	})
	return report
}

// Check applies the contract rules to a report.
//
// TODO(claims spec): enforce "no claim_data reachable from an OWNER message".
// For every message annotated audience = AUDIENCE_OWNER, fail if it, or any
// message reachable from it through fields (the transitive closure Walk
// computes), carries the claim_data message option or a field with the
// claim_data_field option. Until claims exist there is nothing to violate.
func Check(_ Report) []Violation {
	return nil
}
