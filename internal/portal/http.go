package portal

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"unicode/utf8"
)

func newRequestKey() string {
	var token [16]byte
	rand.Read(token[:])
	return hex.EncodeToString(token[:])
}

// Named query parameters are optional, but must have a single nonempty value when present.
func validQueryValues(q url.Values, names ...string) bool {
	for _, name := range names {
		if values, ok := q[name]; ok && (len(values) != 1 || values[0] == "") {
			return false
		}
	}
	return true
}

func parseForm(w http.ResponseWriter, r *http.Request) bool {
	if err := r.ParseForm(); err != nil {
		requestBodyError(w, err, "Invalid form")
		return false
	}
	return true
}

func readJSON(w http.ResponseWriter, r *http.Request, input any) bool {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		requestBodyError(w, err, "Invalid request")
		return false
	}
	if !utf8.Valid(body) || decodeJSON(bytes.NewReader(body), input) != nil {
		http.Error(w, "Invalid request", http.StatusBadRequest)
		return false
	}
	return true
}

func requestBodyError(w http.ResponseWriter, err error, message string) {
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		http.Error(w, "Request too large", http.StatusRequestEntityTooLarge)
		return
	}
	http.Error(w, message, http.StatusBadRequest)
}

func decodeJSON(body io.Reader, input any) error {
	decoder := json.NewDecoder(body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(input); err != nil {
		return err
	}
	err := decoder.Decode(new(any))
	if err == nil {
		return errors.New("unexpected data after JSON request")
	}
	if errors.Is(err, io.EOF) {
		return nil
	}
	return err
}

func writeJSON(w http.ResponseWriter, status int, data any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(data); err != nil {
		slog.Error("write portal response")
	}
}
