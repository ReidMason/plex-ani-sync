package backup

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
)

// Decode reads what Encode made, and fails for a format or version it doesn't know.
func Decode(contents []byte) (Document, error) {
	unpacked, err := gzip.NewReader(bytes.NewReader(contents))
	if err != nil {
		return Document{}, err
	}
	var d Document
	if err := json.NewDecoder(unpacked).Decode(&d); err != nil {
		return Document{}, err
	}
	if d.Format != format || d.Version != version {
		return Document{}, fmt.Errorf("unknown backup format %q version %d", d.Format, d.Version)
	}
	return d, nil
}
