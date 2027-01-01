package sources

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

var fixtureNames = []string{
	"admin.example.com",
	"api.example.com",
	"mail.example.com",
	"status.example.com",
	"www.example.com",
}

func TestNewCRTClient(t *testing.T) {
	client := NewCRTClient(nil)
	if client.BaseURL != DefaultCRTBaseURL {
		t.Errorf("BaseURL = %q, want %q", client.BaseURL, DefaultCRTBaseURL)
	}
	if client.Client == nil {
		t.Fatal("Client = nil, want default client")
	}
	if client.Client.Timeout != 30*time.Second {
		t.Errorf("Client.Timeout = %v, want 30s", client.Client.Timeout)
	}

	custom := &http.Client{Timeout: 5 * time.Second}
	client = NewCRTClient(custom)
	if client.Client != custom {
		t.Error("NewCRTClient did not keep the provided client")
	}
	if client.BaseURL != DefaultCRTBaseURL {
		t.Errorf("BaseURL = %q, want %q", client.BaseURL, DefaultCRTBaseURL)
	}
}

func TestParseCRTFixture(t *testing.T) {
	f, err := os.Open(filepath.Join("testdata", "crtsh.json"))
	if err != nil {
		t.Fatalf("open fixture: %v", err)
	}
	defer f.Close()

	got, err := ParseCRT(f, "Example.COM.")
	if err != nil {
		t.Fatalf("ParseCRT() error = %v", err)
	}
	if !reflect.DeepEqual(got, fixtureNames) {
		t.Fatalf("ParseCRT() = %v, want %v", got, fixtureNames)
	}
}

func TestParseCRTEmpty(t *testing.T) {
	got, err := ParseCRT(strings.NewReader("[]"), "example.com")
	if err != nil {
		t.Fatalf("ParseCRT() error = %v", err)
	}
	if got == nil || len(got) != 0 {
		t.Fatalf("ParseCRT() = %#v, want non-nil empty slice", got)
	}
}

func TestParseCRTMalformed(t *testing.T) {
	tests := []string{
		`{`,
		`not json`,
		`{"name_value":"api.example.com"}`,
		`[] trailing`,
	}
	for _, input := range tests {
		t.Run(input, func(t *testing.T) {
			got, err := ParseCRT(strings.NewReader(input), "example.com")
			if err == nil {
				t.Fatalf("ParseCRT(%q) = %v, want error", input, got)
			}
			if got != nil {
				t.Errorf("ParseCRT() returned %v alongside error", got)
			}
		})
	}
}

func TestParseCRTInvalidBaseDomain(t *testing.T) {
	got, err := ParseCRT(strings.NewReader("[]"), "localhost")
	if err == nil {
		t.Fatalf("ParseCRT() = %v, want error for invalid base domain", got)
	}
}

func TestParseCRTRejectsOversizedResponse(t *testing.T) {
	got, err := parseCRT(strings.NewReader("[]"), "example.com", 1)
	if err == nil {
		t.Fatalf("parseCRT() = %v, want size limit error", got)
	}
	if !strings.Contains(err.Error(), "exceeds") {
		t.Fatalf("parseCRT() error = %q, want size limit error", err)
	}
}

func TestFetchSuccess(t *testing.T) {
	fixture, err := os.ReadFile(filepath.Join("testdata", "crtsh.json"))
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Errorf("method = %q, want GET", r.Method)
		}
		if r.URL.Path != "/" {
			t.Errorf("path = %q, want /", r.URL.Path)
		}
		const wantQuery = "q=%25.example.com&output=json"
		if r.URL.RawQuery != wantQuery {
			t.Errorf("RawQuery = %q, want %q", r.URL.RawQuery, wantQuery)
		}
		if ua := r.Header.Get("User-Agent"); !strings.Contains(ua, "subatlas") {
			t.Errorf("User-Agent = %q, want it to contain subatlas", ua)
		}
		w.Header().Set("Content-Type", "application/json")
		if _, err := w.Write(fixture); err != nil {
			t.Errorf("write response: %v", err)
		}
	}))
	defer server.Close()

	client := NewCRTClient(server.Client())
	client.BaseURL = server.URL
	got, err := client.Fetch(context.Background(), "example.com")
	if err != nil {
		t.Fatalf("Fetch() error = %v", err)
	}
	if !reflect.DeepEqual(got, fixtureNames) {
		t.Fatalf("Fetch() = %v, want %v", got, fixtureNames)
	}
}

func TestFetchNon200(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "upstream unavailable", http.StatusServiceUnavailable)
	}))
	defer server.Close()

	client := NewCRTClient(server.Client())
	client.BaseURL = server.URL
	got, err := client.Fetch(context.Background(), "example.com")
	if err == nil {
		t.Fatalf("Fetch() = %v, want error", got)
	}
	if !strings.Contains(err.Error(), "503") {
		t.Errorf("Fetch() error = %q, want it to mention status 503", err)
	}
	if got != nil {
		t.Errorf("Fetch() returned %v alongside error", got)
	}
}

func TestFetchEscapesDomainAndHandlesTrailingSlash(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			t.Errorf("path = %q, want /", r.URL.Path)
		}
		const wantQuery = "q=%25.b%C3%BCcher.de&output=json"
		if r.URL.RawQuery != wantQuery {
			t.Errorf("RawQuery = %q, want %q", r.URL.RawQuery, wantQuery)
		}
		w.Header().Set("Content-Type", "application/json")
		if _, err := w.Write([]byte(`[]`)); err != nil {
			t.Errorf("write response: %v", err)
		}
	}))
	defer server.Close()

	client := &CRTClient{Client: server.Client(), BaseURL: server.URL + "/"}
	got, err := client.Fetch(context.Background(), "bücher.de")
	if err != nil {
		t.Fatalf("Fetch() error = %v", err)
	}
	if len(got) != 0 {
		t.Fatalf("Fetch() = %v, want empty result", got)
	}
}

func TestFetchMalformedJSON(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, err := w.Write([]byte("not json")); err != nil {
			t.Errorf("write response: %v", err)
		}
	}))
	defer server.Close()

	client := NewCRTClient(server.Client())
	client.BaseURL = server.URL
	got, err := client.Fetch(context.Background(), "example.com")
	if err == nil {
		t.Fatalf("Fetch() = %v, want error", got)
	}
	if got != nil {
		t.Errorf("Fetch() returned %v alongside error", got)
	}
}
