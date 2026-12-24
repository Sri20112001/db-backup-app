package agent

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
)

const testDump = "-- dump\nCREATE TABLE bills (id int);\n"

// fakeServer records the last status the agent reported.
type fakeServer struct {
	mu   sync.Mutex
	last map[string]any
}

func (f *fakeServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var body map[string]any
	_ = json.NewDecoder(r.Body).Decode(&body)
	if body["status"] != nil {
		f.mu.Lock()
		f.last = body
		f.mu.Unlock()
	}
	fmt.Fprint(w, "{}")
}

func (f *fakeServer) lastStatus() map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.last
}

// fakeS3 keeps path-style objects in memory: just enough for the
// PUT/HEAD/GET calls a small backup and restore make.
type fakeS3 struct {
	mu      sync.Mutex
	objects map[string][]byte
	meta    map[string]http.Header
}

func (f *fakeS3) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	key := r.URL.Path
	switch r.Method {
	case http.MethodPut:
		data, err := readS3Body(r)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		meta := http.Header{}
		for name, values := range r.Header {
			if strings.HasPrefix(name, "X-Amz-Meta-") {
				meta[name] = values
			}
		}
		f.objects[key], f.meta[key] = data, meta
		w.Header().Set("ETag", `"test"`)
	case http.MethodHead, http.MethodGet:
		data, ok := f.objects[key]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		for name, values := range f.meta[key] {
			w.Header()[name] = values
		}
		w.Header().Set("Content-Length", strconv.Itoa(len(data)))
		if r.Method == http.MethodGet {
			_, _ = w.Write(data)
		}
	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}

// readS3Body returns the object bytes, unwrapping aws-chunked framing.
func readS3Body(r *http.Request) ([]byte, error) {
	if !strings.Contains(r.Header.Get("Content-Encoding"), "aws-chunked") {
		return io.ReadAll(r.Body)
	}
	br := bufio.NewReader(r.Body)
	var out []byte
	for {
		line, err := br.ReadString('\n')
		if err != nil {
			return nil, err
		}
		size, err := strconv.ParseInt(strings.Split(strings.TrimSpace(line), ";")[0], 16, 64)
		if err != nil {
			return nil, err
		}
		if size == 0 {
			_, err := io.Copy(io.Discard, br) // trailers
			return out, err
		}
		chunk := make([]byte, size)
		if _, err := io.ReadFull(br, chunk); err != nil {
			return nil, err
		}
		out = append(out, chunk...)
		if _, err := br.ReadString('\n'); err != nil {
			return nil, err
		}
	}
}

// installFakePostgres puts pg_dump and psql stand-ins on PATH. pg_dump
// writes testDump; psql copies the file it is asked to replay to the
// returned path, so a test sees exactly what would reach the database.
func installFakePostgres(t *testing.T) string {
	t.Helper()
	bin := t.TempDir()
	replayed := filepath.Join(t.TempDir(), "replayed.sql")
	scripts := map[string]string{
		"pg_dump": `#!/bin/sh
while [ $# -gt 0 ]; do
  if [ "$1" = "-f" ]; then printf '%s' "$FAKE_PG_DUMP" > "$2"; fi
  shift
done
`,
		"psql": `#!/bin/sh
while [ $# -gt 0 ]; do
  if [ "$1" = "-f" ]; then cp "$2" "$FAKE_PG_REPLAYED"; exit 0; fi
  shift
done
echo 1
`,
	}
	for name, body := range scripts {
		if err := os.WriteFile(filepath.Join(bin, name), []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("FAKE_PG_DUMP", testDump)
	t.Setenv("FAKE_PG_REPLAYED", replayed)
	return replayed
}

// Every combination the job wizard offers must restore exactly what was
// dumped, whichever storage it went through.
func TestPostgresBackupRestoreRoundTrip(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses shell-script stand-ins for pg_dump and psql")
	}
	for _, storageType := range []string{"LOCAL", "S3"} {
		for _, mode := range []string{"NORMAL", "COMPRESSED"} {
			for _, encrypted := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s/%s/encrypted=%t", storageType, mode, encrypted), func(t *testing.T) {
					replayed := installFakePostgres(t)
					server := &fakeServer{}
					api := httptest.NewServer(server)
					defer api.Close()

					target := StorageConfig{Type: storageType, Path: t.TempDir()}
					if storageType == "S3" {
						s3 := httptest.NewServer(&fakeS3{objects: map[string][]byte{}, meta: map[string]http.Header{}})
						defer s3.Close()
						target = StorageConfig{
							Type: "S3", Bucket: "backups", Region: "us-east-1", Endpoint: s3.URL,
							UsePathStyle: true, AccessKey: "test", SecretKey: "test",
						}
					}

					runner := NewRunner(Config{Server: api.URL}, NewClient(api.URL, "token"), nil)
					runner.executeBackup(context.Background(), "run-1", &JobConfig{
						JobID: "job-1", OrganizationID: "org-1", Name: "books",
						SourceType: "POSTGRES", SourceDatabase: "books",
						Mode: mode, Encrypted: encrypted,
						StorageType: storageType, Storage: target,
					})
					backup := server.lastStatus()
					if backup["status"] != "COMPLETED" {
						t.Fatalf("backup did not complete: %v", backup)
					}
					storagePath, _ := backup["storage_path"].(string)
					dataKey, _ := backup["data_key"].(string)
					if encrypted != (dataKey != "") {
						t.Fatalf("encrypted=%t but data key present=%t", encrypted, dataKey != "")
					}

					runner.executeRestore(context.Background(), &Restore{
						ID: "restore-1", SourceType: "POSTGRES", TargetDatabase: "books_copy",
						StoragePath: storagePath, StorageType: storageType, Storage: target,
						DataKey: dataKey,
					})
					if restore := server.lastStatus(); restore["status"] != "COMPLETED" {
						t.Fatalf("restore did not complete: %v", restore)
					}
					got, err := os.ReadFile(replayed)
					if err != nil {
						t.Fatal(err)
					}
					if string(got) != testDump {
						t.Fatalf("restored SQL differs from the dump: %q", got)
					}
				})
			}
		}
	}
}

func TestIsGzipFile(t *testing.T) {
	cases := map[string]struct {
		data []byte
		want bool
	}{
		"gzip":  {[]byte{0x1f, 0x8b, 0x08}, true},
		"sql":   {[]byte("-- dump"), false},
		"short": {[]byte{0x1f}, false},
		"empty": {nil, false},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "payload")
			if err := os.WriteFile(path, tc.data, 0o600); err != nil {
				t.Fatal(err)
			}
			got, err := isGzipFile(path)
			if err != nil || got != tc.want {
				t.Fatalf("got %t, %v; want %t", got, err, tc.want)
			}
		})
	}
}
