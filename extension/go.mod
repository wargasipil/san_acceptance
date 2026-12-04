// An empty module on purpose: it keeps the extension (and its node_modules,
// which npm fills with thousands of folders) out of the san_acceptance Go
// module, so `go vet ./...`, `go test ./...` and Watch never walk it.
module github.com/wargasipil/san_acceptance/extension

go 1.26.0
