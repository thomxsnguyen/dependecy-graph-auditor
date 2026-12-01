package sourcehttp

import (
	"encoding/json"
	"fmt"
	"io"
)

// DecodeJSON bounds source memory independently of Content-Length headers.
func DecodeJSON(body io.Reader, limit int64, dst any) error {
	data, err := io.ReadAll(io.LimitReader(body, limit+1))
	if err != nil {
		return err
	}
	if int64(len(data)) > limit {
		return fmt.Errorf("source response exceeds %d MiB limit", limit>>20)
	}
	return json.Unmarshal(data, dst)
}
