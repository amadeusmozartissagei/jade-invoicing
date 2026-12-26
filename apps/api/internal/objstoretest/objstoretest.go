// Package objstoretest gives tests a file store: the Supabase Storage of the
// local stack when TEST_S3_* is set, as in CI (ADR 0017, D7), else one in
// memory (ADR 0018).
package objstoretest

import (
	"encoding/xml"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/amadeusmozartissagei/jade-invoicing/apps/api/internal/objstore"
)

// Config is the real Storage, for tests of what it accepts and refuses. It
// reads TEST_S3_ENDPOINT, TEST_S3_REGION, TEST_S3_ACCESS_KEY_ID and
// TEST_S3_SECRET_ACCESS_KEY (`supabase status` prints the local values).
// Without them the test is skipped locally but fails in CI.
func Config(t *testing.T) objstore.Config {
	t.Helper()
	cfg, ok := fromEnv()
	if !ok {
		if os.Getenv("CI") != "" {
			t.Fatal("TEST_S3_* is not set in CI")
		}
		t.Skip("TEST_S3_* not set; this test needs the real Supabase Storage and runs in CI")
	}
	return cfg
}

// Store returns a store for the real bucket, or one in memory when TEST_S3_*
// is not set. In CI it is always the real one.
func Store(t *testing.T) *objstore.Store {
	t.Helper()
	cfg, ok := fromEnv()
	if !ok {
		if os.Getenv("CI") != "" {
			t.Fatal("TEST_S3_* is not set in CI")
		}
		cfg.Endpoint, cfg.AccessKeyID, cfg.SecretAccessKey = inMemory(t), "test", "test"
	}
	s, err := objstore.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func fromEnv() (objstore.Config, bool) {
	cfg := objstore.Config{
		Endpoint:        os.Getenv("TEST_S3_ENDPOINT"),
		Region:          os.Getenv("TEST_S3_REGION"),
		AccessKeyID:     os.Getenv("TEST_S3_ACCESS_KEY_ID"),
		SecretAccessKey: os.Getenv("TEST_S3_SECRET_ACCESS_KEY"),
		Bucket:          objstore.InvoiceFilesBucket,
	}
	if cfg.Region == "" {
		cfg.Region = "local"
	}
	return cfg, cfg.Endpoint != "" && cfg.AccessKeyID != "" && cfg.SecretAccessKey != ""
}

func inMemory(t *testing.T) string {
	srv := httptest.NewServer(Memory())
	t.Cleanup(srv.Close)
	return srv.URL
}

// Memory serves PUT, GET, and DELETE of whole objects by path, and the list
// of the objects below a prefix, as far as objstore asks. It does not check
// signatures, so it proves nothing about access.
func Memory() http.Handler {
	type object struct {
		contentType string
		body        []byte
	}
	var mu sync.Mutex
	objects := map[string]object{}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch r.Method {
		case http.MethodPut:
			b, err := io.ReadAll(r.Body)
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			objects[r.URL.Path] = object{r.Header.Get("Content-Type"), b}
		case http.MethodDelete:
			delete(objects, r.URL.Path)
			w.WriteHeader(http.StatusNoContent)
		case http.MethodGet:
			if q := r.URL.Query(); q.Get("list-type") == "2" {
				type content struct{ Key string }
				var list struct {
					XMLName  xml.Name `xml:"ListBucketResult"`
					Contents []content
				}
				bucket := strings.TrimSuffix(r.URL.Path, "/") + "/"
				for path := range objects {
					if strings.HasPrefix(path, bucket+q.Get("prefix")) {
						list.Contents = append(list.Contents, content{strings.TrimPrefix(path, bucket)})
					}
				}
				_ = xml.NewEncoder(w).Encode(list)
				return
			}
			o, ok := objects[r.URL.Path]
			if !ok {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Content-Type", o.contentType)
			_, _ = w.Write(o.body)
		default:
			http.Error(w, r.Method, http.StatusNotImplemented)
		}
	})
}
