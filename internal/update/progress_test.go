package update

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
)

func TestDownloadReportsProgress(t *testing.T) {
	body := strings.Repeat("x", 300_000)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Length", strconv.Itoa(len(body)))
		w.Write([]byte(body))
	}))
	defer srv.Close()
	u := &Updater{HTTP: srv.Client()}
	var calls int
	var done, total int64
	data, err := u.get(context.Background(), srv.URL, func(d, t int64) { calls++; done, total = d, t })
	if err != nil || len(data) != len(body) {
		t.Fatalf("got %d bytes, err %v", len(data), err)
	}
	if calls < 2 || done != int64(len(body)) || total != int64(len(body)) {
		t.Errorf("calls=%d done=%d total=%d", calls, done, total)
	}
}
