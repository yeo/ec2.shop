package indexer

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yeo/ec2shop/finder/common"
	"github.com/yeo/ec2shop/finder/ec2"
)

const (
	price = `{"regions":{"New Region":{"z9 large New Region Linux":{"Instance Type":"z9.large","price":"1"}}}}`
	// Truncated on purpose after products: the indexer must not read any further
	offer = `{"formatVersion":"v1.0","products":{
		"A":{"attributes":{"instanceType":"g9.large","gpu":"0.5"}},
		"B":{"attributes":{"instanceType":"g9.large","gpu":"0.5","gpuMemory":"12 GB HBM3"}},
		"C":{"attributes":{"instanceType":"g9","gpu":"8","gpuMemory":"NA"}},
		"D":{"attributes":{"instanceType":"m9.large"}}
	},"terms":{`
)

func TestRun(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasPrefix(r.URL.Path, "/us-"):
			w.Write([]byte(offer))
		case strings.HasPrefix(r.URL.Path, "/ec2-ondemand-without-sec-sel/New Region/"):
			w.Write([]byte(price))
		case strings.HasPrefix(r.URL.Path, "/ec2-reservedinstance/1 year/"):
			w.WriteHeader(http.StatusInternalServerError)
		case strings.HasPrefix(r.URL.Path, "/ec2-reservedinstance/3 year/"):
			w.Write([]byte(`{"regions":{}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	dir := t.TempDir()
	kept := []string{"new-1-reservedinstance-1y.json", "new-1-reservedinstance-3y.json"}
	for _, f := range kept {
		os.WriteFile(filepath.Join(dir, f), []byte("old"), 0o644)
	}

	x := New(dir)
	x.PriceURL, x.OfferURL, x.retryDelay = srv.URL, srv.URL, 0
	err := x.Run(context.Background(), &common.RegionSet{
		IDs:       []string{"new-1"},
		IDToNames: map[string]string{"new-1": "New Region"},
	})
	if err == nil || strings.Count(err.Error(), "new-1") != 2 {
		t.Fatalf("want an error for each of the 2 broken feeds, got %v", err)
	}

	if got, _ := os.ReadFile(filepath.Join(dir, "new-1-ondemand.json")); string(got) != price {
		t.Errorf("ondemand = %q", got)
	}
	for _, f := range kept {
		if got, _ := os.ReadFile(filepath.Join(dir, f)); string(got) != "old" {
			t.Errorf("%s was overwritten with %q", f, got)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "new-1-previousgen-ondemand.json")); err == nil {
		t.Error("wrote a file for a feed that doesn't exist")
	}

	gpus, err := ec2.LoadGPUInfo(filepath.Join(dir, ec2.IndexedGPUFile))
	if err != nil {
		t.Fatal(err)
	}
	g := gpus["g9.large"]
	if len(gpus) != 1 || g == nil || g.Core != 0.5 || g.Mem != 12 || g.MemUnit != "GB HBM3" {
		t.Errorf("gpus = %+v, g9.large = %+v", gpus, g)
	}
}

func TestParseProductsTruncated(t *testing.T) {
	cut := offer[:strings.Index(offer, `"D"`)]
	if err := parseProducts(strings.NewReader(cut), map[string]*ec2.GPUInfo{}); err == nil {
		t.Error("a truncated download must be an error")
	}
}
