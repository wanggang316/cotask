package storage

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLocalKeepsAFileUnderItsKey(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	l := NewLocal(dir)
	if err := l.Put(ctx, "tasks/t1/a/shot.png", strings.NewReader("png"), 3, "image/png"); err != nil {
		t.Fatal(err)
	}
	r, err := l.Open(ctx, "tasks/t1/a/shot.png")
	if err != nil {
		t.Fatal(err)
	}
	data, _ := io.ReadAll(r)
	r.Close()
	if string(data) != "png" {
		t.Fatalf("content: %q", data)
	}
	// No temporary file stays beside the stored one.
	entries, _ := os.ReadDir(filepath.Join(dir, "tasks/t1/a"))
	if len(entries) != 1 {
		t.Fatalf("files in the directory: %v", entries)
	}
	if url, _ := l.URL(ctx, "tasks/t1/a/shot.png", "shot.png", "image/png", 0); url != "" {
		t.Fatalf("the local storage has no direct link, got %q", url)
	}
	if err := l.Delete(ctx, "tasks/t1/a/shot.png"); err != nil {
		t.Fatal(err)
	}
	if _, err := l.Open(ctx, "tasks/t1/a/shot.png"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a deleted file: %v", err)
	}
	if err := l.Delete(ctx, "tasks/t1/a/shot.png"); err != nil {
		t.Fatalf("a second delete is not an error: %v", err)
	}
}

func TestLocalKeyCannotLeaveTheDirectory(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	l := NewLocal(filepath.Join(root, "uploads"))
	if err := l.Put(ctx, "../../escape.txt", strings.NewReader("x"), 1, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "escape.txt")); err == nil {
		t.Fatal("the file left the storage directory")
	}
	if _, err := os.Stat(filepath.Join(root, "uploads", "escape.txt")); err != nil {
		t.Fatalf("the key must stay inside the directory: %v", err)
	}
	if err := l.Put(ctx, "", strings.NewReader("x"), 1, ""); err == nil {
		t.Fatal("an empty key is invalid")
	}
}

func TestS3PrefixAndLink(t *testing.T) {
	s, err := NewS3(S3Config{Bucket: "files", Prefix: "/cotask", Region: "us-east-1", AccessKey: "AK", SecretKey: "SK"})
	if err != nil {
		t.Fatal(err)
	}
	if got := s.Describe(); got != "s3://files/cotask/" {
		t.Fatalf("describe: %s", got)
	}
	// A presigned link is made without a request to the service.
	link, err := s.URL(context.Background(), "tasks/t1/a/shot one.png", "shot one.png", "image/png", 30*60*1e9)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"files", "cotask/tasks/t1/a/shot%20one.png", "X-Amz-Signature=", "X-Amz-Expires=1800", "response-content-type=image%2Fpng"} {
		if !strings.Contains(link, want) {
			t.Fatalf("the link needs %q: %s", want, link)
		}
	}
	if _, err := NewS3(S3Config{}); err == nil {
		t.Fatal("a storage without a bucket is invalid")
	}
}
