package s3

import (
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestPresign(t *testing.T) {
	c := &Client{AccountID: "test-account", AccessKey: "AKID", SecretKey: "secret", Bucket: "bkt", HTTP: http.DefaultClient}
	u, err := c.Presign(http.MethodGet, "img/abc.webp", time.Hour, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"https://test-account.r2.cloudflarestorage.com/bkt/img/abc.webp",
		"X-Amz-Algorithm=AWS4-HMAC-SHA256",
		"X-Amz-Signature=",
		"X-Amz-Expires=3600",
	} {
		if !strings.Contains(u, want) {
			t.Errorf("presigned URL missing %q: %s", want, u)
		}
	}
	put, err := c.Presign(http.MethodPut, "staging/u/a", 5*time.Minute, map[string]string{"content-type": "image/png"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(put, "X-Amz-SignedHeaders=") || !strings.Contains(put, "content-type") {
		t.Errorf("PUT presign should bind content-type: %s", put)
	}
}
