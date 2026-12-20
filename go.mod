module github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab

// Kept at 1.27.0 on purpose, not at the pinned toolchain (1.27.5 in mise.toml):
// golangci-lint 2.16.0 is built with go1.27.4 and refuses a higher language
// target. Raise it once golangci-lint ships a build with a newer Go.
go 1.27.0

tool (
	connectrpc.com/connect/cmd/protoc-gen-connect-go
	google.golang.org/protobuf/cmd/protoc-gen-go
)

require (
	connectrpc.com/connect v1.21.1
	google.golang.org/protobuf v1.36.12
)
