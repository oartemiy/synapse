package portal

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
)

func parseForm(w http.ResponseWriter, r *http.Request) bool {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "Invalid form", http.StatusBadRequest)
		return false
	}
	return true
}

func readJSON(w http.ResponseWriter, r *http.Request, input any) bool {
	if err := decodeJSON(r.Body, input); err != nil {
		http.Error(w, "Invalid request", http.StatusBadRequest)
		return false
	}
	return true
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
