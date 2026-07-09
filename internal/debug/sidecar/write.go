package sidecar

import (
	"encoding/json"
	"os"
)

// ToJSON marshals the Doc to a pretty-printed JSON byte slice.
// Two-space indented so a human reading the file on the terminal
// can still find things.
func (d *Doc) ToJSON() ([]byte, error) {
	return json.MarshalIndent(d, "", "  ")
}

// WriteFile marshals the Doc and writes it to `path`, creating
// intermediate directories on demand. Meant to be called at the
// end of a build; not safe for concurrent use.
func (d *Doc) WriteFile(path string) error {
	data, err := d.ToJSON()
	if err != nil {
		return err
	}

	return os.WriteFile(path, data, 0o644)
}

// Parse decodes a sidecar document. Debug adapters use this to
// read a previously-emitted output.sova-debug.json.
func Parse(data []byte) (*Doc, error) {
	var doc Doc
	if err := json.Unmarshal(data, &doc); err != nil {
		return nil, err
	}

	return &doc, nil
}

// ParseFile is the on-disk convenience wrapper around Parse.
func ParseFile(path string) (*Doc, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}

	return Parse(data)
}
