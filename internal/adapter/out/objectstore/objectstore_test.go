package objectstore

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"os"
	"strconv"
	"sync/atomic"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"

	"github.com/DiheMoe/ZefiroBot/internal/app/port"
)

const garageConfig = `metadata_dir = "/var/lib/garage/meta"
data_dir = "/var/lib/garage/data"
db_engine = "sqlite"
replication_factor = 1
rpc_bind_addr = "[::]:3901"
rpc_public_addr = "127.0.0.1:3901"

[s3_api]
s3_region = "garage"
api_bind_addr = "[::]:3900"

[s3_web]
bind_addr = "[::]:3902"
root_domain = ".web.garage"
`

var (
	garage    testcontainers.Container
	endpoint  string
	website   string
	keyID     = "GK" + randomHex(12)
	secret    = randomHex(32)
	bucketSeq atomic.Int64
)

func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func TestMain(m *testing.M) {
	os.Exit(run(m))
}

func run(m *testing.M) int {
	if os.Getenv("ZEFIRO_NO_DOCKER") != "" {
		fmt.Println("跳过这个包的测试：设置了 ZEFIRO_NO_DOCKER，沙箱里不能启动容器")
		return 0
	}
	ctx := context.Background()
	var err error
	garage, err = testcontainers.Run(ctx, "dxflrs/garage:v2.6.0",
		testcontainers.WithCmd("/garage", "server", "--single-node", "--default-access-key"),
		testcontainers.WithEnv(map[string]string{
			"GARAGE_RPC_SECRET":         randomHex(32),
			"GARAGE_DEFAULT_ACCESS_KEY": keyID,
			"GARAGE_DEFAULT_SECRET_KEY": secret,
		}),
		testcontainers.WithFiles(testcontainers.ContainerFile{Reader: bytes.NewReader([]byte(garageConfig)), ContainerFilePath: "/etc/garage.toml", FileMode: 0o644}),
		testcontainers.WithExposedPorts("3900/tcp", "3902/tcp"),
		testcontainers.WithWaitStrategy(wait.ForLog("S3 API server listening")),
	)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	defer func() { _ = testcontainers.TerminateContainer(garage) }()
	endpoint, err = garage.PortEndpoint(ctx, "3900/tcp", "http")
	if err == nil {
		website, err = garage.PortEndpoint(ctx, "3902/tcp", "http")
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	return m.Run()
}

func newStore(t *testing.T) *Store {
	t.Helper()
	bucket := "test-" + strconv.FormatInt(bucketSeq.Add(1), 10)
	for _, cmd := range [][]string{
		{"/garage", "bucket", "create", bucket},
		{"/garage", "bucket", "allow", "--read", "--write", "--owner", bucket, "--key", keyID},
		{"/garage", "bucket", "website", "--allow", bucket},
	} {
		code, out, err := garage.Exec(t.Context(), cmd)
		if err != nil || code != 0 {
			output, _ := io.ReadAll(out)
			t.Fatalf("%v = %d, %v: %s", cmd, code, err, output)
		}
	}
	return New(Config{Endpoint: endpoint, Region: "garage", Bucket: bucket, AccessKeyID: keyID, SecretAccessKey: secret, PathStyle: true, PublicURL: website})
}

func TestAnObjectReadsBackAsWrittenAndAMissingOneIsNotFound(t *testing.T) {
	s := newStore(t)
	data := bytes.Repeat([]byte{0xff, 0xd8, 0x00, 0x42}, 100_000)

	if err := s.Put(t.Context(), "images/a", "image/jpeg", data); err != nil {
		t.Fatal(err)
	}
	got, err := s.Get(t.Context(), "images/a")
	if err != nil || !bytes.Equal(got, data) {
		t.Fatalf("Get = %d bytes, %v, want the %d bytes written", len(got), err, len(data))
	}
	if _, err := s.Get(t.Context(), "images/missing"); !errors.Is(err, port.ErrNotFound) {
		t.Fatalf("Get of a missing object = %v, want ErrNotFound", err)
	}
}

func TestAPublishedFileDownloadsFromItsLinkInsteadOfOpeningInTheBrowser(t *testing.T) {
	s := newStore(t)
	link, err := s.Publish(t.Context(), "downloads/token/报告 (1) [a&b].html", []byte("<script>1</script>"))
	if err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, link, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Host = s.bucket
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	if err != nil || resp.StatusCode != http.StatusOK || string(body) != "<script>1</script>" || resp.Header.Get("Content-Disposition") != "attachment" {
		t.Fatalf("GET %s = %d %q as %q, %v, want the file as an attachment", link, resp.StatusCode, body, resp.Header.Get("Content-Disposition"), err)
	}
}

func TestSetExpiryRuleSetsOneRulePerIDAndKeepsTheBucketsOtherRules(t *testing.T) {
	s := newStore(t)
	other := types.LifecycleRule{
		ID:                             aws.String("someone-else"),
		Status:                         types.ExpirationStatusEnabled,
		Filter:                         &types.LifecycleRuleFilter{Prefix: aws.String("logs/")},
		AbortIncompleteMultipartUpload: &types.AbortIncompleteMultipartUpload{DaysAfterInitiation: aws.Int32(1)},
	}
	if _, err := s.client.PutBucketLifecycleConfiguration(t.Context(), &s3.PutBucketLifecycleConfigurationInput{
		Bucket:                 aws.String(s.bucket),
		LifecycleConfiguration: &types.BucketLifecycleConfiguration{Rules: []types.LifecycleRule{other}},
	}); err != nil {
		t.Fatal(err)
	}

	for _, days := range []int32{3, 7} {
		if err := s.SetExpiryRule(t.Context(), "images", "images/", days); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.SetExpiryRule(t.Context(), "downloads", "downloads/", 30); err != nil {
		t.Fatal(err)
	}

	out, err := s.client.GetBucketLifecycleConfiguration(t.Context(), &s3.GetBucketLifecycleConfigurationInput{Bucket: aws.String(s.bucket)})
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, r := range out.Rules {
		var days int32
		if r.Expiration != nil {
			days = aws.ToInt32(r.Expiration.Days)
		}
		got[aws.ToString(r.ID)] = fmt.Sprintf("%s %d", aws.ToString(r.Filter.Prefix), days)
	}
	want := map[string]string{"someone-else": "logs/ 0", "images": "images/ 7", "downloads": "downloads/ 30"}
	if len(out.Rules) != len(want) || !maps.Equal(got, want) {
		t.Fatalf("rules = %v out of %d, want %v", got, len(out.Rules), want)
	}
}

func TestSetExpiryRuleWorksOnABucketWithoutRules(t *testing.T) {
	s := newStore(t)

	if err := s.SetExpiryRule(t.Context(), "images", "images/", 7); err != nil {
		t.Fatal(err)
	}
}
