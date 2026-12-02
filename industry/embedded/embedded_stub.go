//go:build !industrypack

package embedded

// Pack is nil in a build without the generated pack. The real pack needs
// -tags industrypack and the cmd/industrypack step that writes pack.json.gz.
var Pack []byte
