package sidecar

import (
	"encoding/json"
	"os"
)

func (d *Doc) ToJSON() ([]byte, error) {
	return json.MarshalIndent(d, "", "  ")
}

func (d *Doc) WriteFile(path string) error {
	data, err := d.ToJSON()
	if err != nil {
		return err
	}

	return os.WriteFile(path, data, 0o644)
}

func Parse(data []byte) (*Doc, error) {
	var doc Doc
	if err := json.Unmarshal(data, &doc); err != nil {
		return nil, err
	}

	return &doc, nil
}

func ParseFile(path string) (*Doc, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}

	return Parse(data)
}
