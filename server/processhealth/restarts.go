package processhealth

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"time"
)

// RestartRecord is what the process monitor appends each time it asks systemd to restart a
// service. The monitor has no database connection, so the record is a local file line that the
// web application's bridge later copies into kb.system_events.
type RestartRecord struct {
	At          time.Time `json:"at"`
	Service     string    `json:"service"`
	Unit        string    `json:"unit"`
	Reason      string    `json:"reason"`
	Message     string    `json:"message,omitempty"`
	IncidentKey string    `json:"incident,omitempty"`
	Scheduled   bool      `json:"scheduled"`       // false when systemctl refused or failed
	Error       string    `json:"error,omitempty"` // set when Scheduled is false
}

// AppendRestarts adds records to the JSON-lines file at path.
func AppendRestarts(path string, records []RestartRecord) error {
	if len(records) == 0 {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0750); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0644)
	if err != nil {
		return err
	}
	defer f.Close()
	// The monitor runs as root; the application imports these records as an unprivileged user.
	if err := f.Chmod(0644); err != nil {
		return err
	}
	for _, r := range records {
		if err := json.NewEncoder(f).Encode(r); err != nil {
			return err
		}
	}
	return f.Sync()
}

// ReadRestarts returns the records at or after since. A missing file is not an error.
// A line that does not parse is skipped, so one torn write cannot block delivery.
func ReadRestarts(path string, since time.Time) ([]RestartRecord, error) {
	f, err := os.Open(path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var out []RestartRecord
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for sc.Scan() {
		var r RestartRecord
		if json.Unmarshal(sc.Bytes(), &r) != nil || r.Service == "" || r.At.IsZero() || r.At.Before(since) {
			continue
		}
		out = append(out, r)
	}
	return out, sc.Err()
}
