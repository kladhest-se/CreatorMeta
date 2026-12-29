package main

import (
	"bytes"
	"log"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestPlexDiagnostics(t *testing.T) {
	s, err := openService(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	defer log.SetOutput(log.Writer())
	log.SetOutput(&buf)
	ask(t, s, `{"type":4,"filename":"/privatefolder/file.mkv","guid":"privateguid"}`)
	for _, path := range []string{"/tv", "/tv/library/metadata/privateid/images?X-Plex-Token=secret"} {
		s.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", path, nil))
	}
	for _, want := range []string{"plex match type=4 filename=true", "matches=0", "provider discovery", "status=404"} {
		if !strings.Contains(buf.String(), want) {
			t.Fatal(buf.String())
		}
	}
	for _, bad := range []string{"privatefolder", "privateguid", "privateid", "secret"} {
		if strings.Contains(buf.String(), bad) {
			t.Fatal(buf.String())
		}
	}
}
