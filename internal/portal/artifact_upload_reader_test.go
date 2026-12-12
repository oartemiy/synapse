package portal

import (
	"bytes"
	"errors"
	"io"
	"mime/multipart"
	"strings"
	"testing"
)

func TestUploadReaderRepeatsEOF(t *testing.T) {
	var wire bytes.Buffer
	form := multipart.NewWriter(&wire)
	part, err := form.CreateFormFile("file", "notes.txt")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(part, "notes"); err != nil {
		t.Fatal(err)
	}
	if err := form.Close(); err != nil {
		t.Fatal(err)
	}

	body := strings.NewReader(wire.String())
	reader := multipart.NewReader(body, form.Boundary())
	file, err := reader.NextRawPart()
	if err != nil {
		t.Fatal(err)
	}
	stream := &uploadFile{file: file, multipart: reader, body: body}
	if data, err := io.ReadAll(stream); err != nil || string(data) != "notes" {
		t.Fatalf("upload stream returned %q, %v", data, err)
	}
	var probe [1]byte
	for range 2 {
		if n, err := stream.Read(probe[:]); n != 0 || !errors.Is(err, io.EOF) {
			t.Fatalf("read after EOF returned %d bytes, %v", n, err)
		}
	}
}
