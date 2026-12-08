package remote

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestTimeoutAndMalformedResponse(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/slow" {
			<-r.Context().Done()
			return
		}
		w.Write([]byte("not json"))
	}))
	defer s.Close()
	c := New(s.URL, "Test")
	c.HTTP.Timeout = 20 * time.Millisecond
	if _, err := c.Do(context.Background(), "GET", "/slow", "", nil, nil); err == nil || Describe(err).Status != 504 {
		t.Fatalf("%v", err)
	}
	var value any
	if _, err := c.Do(context.Background(), "GET", "/bad", "", nil, &value); err == nil || Describe(err).Status != 502 {
		t.Fatalf("%v", err)
	}
}
