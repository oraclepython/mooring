package api

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

type failFlush struct{ *httptest.ResponseRecorder }

func (failFlush) FlushError() error { return errors.New("flush failed") }

func TestAPIPrefixWriterFlushError(t *testing.T) {
	w := &apiPrefixWriter{ResponseWriter: failFlush{httptest.NewRecorder()}}
	if err := http.NewResponseController(w).Flush(); err == nil || err.Error() != "flush failed" {
		t.Errorf("flush error lost: %v", err)
	}
}
