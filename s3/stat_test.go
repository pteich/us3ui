package s3

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/minio/minio-go/v7"

	"github.com/pteich/us3ui/config"
	"github.com/pteich/us3ui/storage"
)

// A HEAD response lands in the fields: the server's metadata headers under
// their own names, and what the client derives from them.
func TestStatObjectReportsMetadata(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodHead {
			t.Errorf("%s %s: only a HEAD is expected", r.Method, r.URL)
		}
		h := w.Header()
		h.Set("Content-Type", "text/plain")
		h.Set("Content-Length", "1500")
		h.Set("Last-Modified", "Wed, 21 Oct 2015 07:28:00 GMT")
		h.Set("ETag", `"abc123"`)
		h.Set("Cache-Control", "max-age=60")
		h.Set("Expires", "Wed, 21 Oct 2037 07:28:00 GMT")
		h.Set("X-Amz-Storage-Class", "STANDARD")
		h.Set("X-Amz-Meta-Empty", "")
		h.Set("X-Amz-Meta-Owner", "alice")
		h.Set("X-Amz-Tagging-Count", "2")
		h.Set("X-Amz-Version-Id", "null")
	}))
	defer server.Close()

	svc, err := New(config.S3Config{Endpoint: strings.TrimPrefix(server.URL, "http://"), Bucket: "bucket", Region: "us-east-1"})
	if err != nil {
		t.Fatal(err)
	}
	info, err := svc.StatObject(context.Background(), "logs/app.log")
	if err != nil {
		t.Fatal(err)
	}
	if info.Key != "logs/app.log" || info.Size != 1500 || info.ContentType != "text/plain" || info.ETag != "abc123" {
		t.Errorf("stat = %+v", info)
	}
	want := []storage.Field{
		{Name: "S3 URI", Value: "s3://bucket/logs/app.log"},
		{Name: "Expires", Value: "Wed, 21 Oct 2037 07:28:00 GMT"},
		{Name: "Cache-Control", Value: "max-age=60"},
		{Name: "X-Amz-Meta-Empty", Value: ""},
		{Name: "X-Amz-Meta-Owner", Value: "alice"},
		{Name: "X-Amz-Storage-Class", Value: "STANDARD"},
		{Name: "Tag count", Value: "2"},
	}
	if !slices.Equal(info.Metadata, want) {
		t.Errorf("metadata = %+v, want %+v", info.Metadata, want)
	}
}

func TestStatFields(t *testing.T) {
	for _, tc := range []struct {
		name string
		o    minio.ObjectInfo
		want []storage.Field
	}{
		{
			name: "server sends tags and a version",
			o: minio.ObjectInfo{
				Key:       "logs/app.log",
				VersionID: "v7",
				Metadata: http.Header{
					"Content-Type":        {"text/plain"},
					"Cache-Control":       {"max-age=60"},
					"X-Amz-Storage-Class": {"STANDARD"},
					"X-Amz-Meta-Owner":    {"alice"},
				},
				UserTags: minio.URLMap{"env": "prod", "team": "sre", "empty": ""},
			},
			want: []storage.Field{
				{Name: "S3 URI", Value: "s3://bkt/logs/app.log"},
				{Name: "Version ID", Value: "v7"},
				{Name: "Cache-Control", Value: "max-age=60"},
				{Name: "X-Amz-Meta-Owner", Value: "alice"},
				{Name: "X-Amz-Storage-Class", Value: "STANDARD"},
				{Name: "Tag: empty", Value: ""},
				{Name: "Tag: env", Value: "prod"},
				{Name: "Tag: team", Value: "sre"},
			},
		},
		{
			name: "AWS reports only a tag count and no version",
			o: minio.ObjectInfo{
				Key:       "a.txt",
				VersionID: "null",
				Metadata: http.Header{
					"Content-Type":        {"text/plain"},
					"X-Amz-Tagging-Count": {"2"},
				},
				UserTagCount: 2,
			},
			want: []storage.Field{
				{Name: "S3 URI", Value: "s3://bkt/a.txt"},
				{Name: "Tag count", Value: "2"},
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := statFields("bkt", tc.o); !slices.Equal(got, tc.want) {
				t.Errorf("statFields = %+v, want %+v", got, tc.want)
			}
		})
	}
}
