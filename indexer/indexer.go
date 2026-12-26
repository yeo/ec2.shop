// Package indexer downloads the public AWS EC2 price feeds into the data
// directory. Nothing about regions or instance types is hardcoded: whatever AWS
// publishes is what we store.
package indexer

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/yeo/ec2shop/finder/common"
)

const (
	priceBaseURL = "https://b0.p.awsstatic.com/pricing/2.0/meteredUnitMaps/ec2/USD/current"
	offerBaseURL = "https://pricing.us-east-1.amazonaws.com/offers/v1.0/aws/AmazonEC2/current"

	workers  = 8
	attempts = 3
)

// feeds maps the file suffix that finder/ec2 loads to its path on the AWS price
// feed. %s is the escaped region name.
var feeds = map[string]string{
	"ondemand":                        "/ec2-ondemand-without-sec-sel/%s/Linux/index.json",
	"previousgen-ondemand":            "/previousgen-ondemand/%s/Linux/index.json",
	"reservedinstance-1y":             "/ec2-reservedinstance/1%%20year/No%%20Upfront/%s/Linux/Shared/index.json",
	"reservedinstance-3y":             "/ec2-reservedinstance/3%%20year/No%%20Upfront/%s/Linux/Shared/index.json",
	"reservedinstance-convertible-1y": "/ec2-reservedinstance-convertible/1%%20year/No%%20Upfront/%s/Linux/Shared/index.json",
	"reservedinstance-convertible-3y": "/ec2-reservedinstance-convertible/3%%20year/No%%20Upfront/%s/Linux/Shared/index.json",
}

// Regions whose offer file is scanned for GPU specs. New hardware launches in
// these first. When both list a type, the first one wins.
var gpuRegions = []string{"us-east-1", "us-west-2"}

// errNotOffered means AWS has no such feed, e.g. a local zone without RI
var errNotOffered = errors.New("not offered")

type Indexer struct {
	Dir      string
	PriceURL string
	OfferURL string

	client *http.Client
	// retryDelay is multiplied by the attempt number
	retryDelay time.Duration
}

func New(dir string) *Indexer {
	return &Indexer{
		Dir:        dir,
		PriceURL:   priceBaseURL,
		OfferURL:   offerBaseURL,
		client:     &http.Client{},
		retryDelay: 2 * time.Second,
	}
}

// Run refreshes every feed for the given regions. A feed that fails keeps its
// previous file, so the data left on disk is always loadable.
func (x *Indexer) Run(ctx context.Context, regions *common.RegionSet) error {
	t0 := time.Now()

	if err := os.MkdirAll(x.Dir, 0o755); err != nil {
		return err
	}

	type job struct{ name, code, feed string }
	jobs := make(chan job)

	var (
		wg      sync.WaitGroup
		mu      sync.Mutex
		errs    []error
		updated int
	)

	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := range jobs {
				u := x.PriceURL + fmt.Sprintf(feeds[j.feed], url.PathEscape(j.name))
				err := x.download(ctx, u, filepath.Join(x.Dir, j.code+"-"+j.feed+".json"))

				mu.Lock()
				if err == nil {
					updated++
				} else if !errors.Is(err, errNotOffered) {
					errs = append(errs, fmt.Errorf("%s %s: %w", j.code, j.feed, err))
				}
				mu.Unlock()
			}
		}()
	}

	for code, name := range regions.IDToNames {
		for feed := range feeds {
			jobs <- job{name, code, feed}
		}
	}
	close(jobs)
	wg.Wait()

	if err := x.indexGPU(ctx); err != nil {
		errs = append(errs, fmt.Errorf("gpu: %w", err))
	}

	slog.Info("indexed ec2 price", "regions", len(regions.IDs), "updated", updated, "failed", len(errs), "took", time.Since(t0).Round(time.Second))

	// AWS answered "no such feed" for everything: the feed has moved
	if updated == 0 && len(errs) == 0 {
		return errors.New("no price feed found")
	}
	return errors.Join(errs...)
}

func (x *Indexer) download(ctx context.Context, u, filename string) error {
	var err error
	for i := 0; i < attempts; i++ {
		if i > 0 {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(time.Duration(i) * x.retryDelay):
			}
		}

		var body []byte
		body, err = x.fetchPrice(ctx, u)
		if err == nil {
			return writeFile(filename, body)
		}
		if errors.Is(err, errNotOffered) {
			return err
		}
	}
	return err
}

func (x *Indexer) fetchPrice(ctx context.Context, u string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()

	body, err := x.get(ctx, u)
	if err != nil {
		return nil, err
	}
	defer body.Close()

	data, err := io.ReadAll(body)
	if err != nil {
		return nil, err
	}

	// Never replace good data with an error page or an empty manifest
	var manifest common.PriceManifest
	if err := json.Unmarshal(data, &manifest); err != nil {
		return nil, err
	}
	for _, prices := range manifest.Regions {
		if len(prices) > 0 {
			return data, nil
		}
	}
	return nil, errors.New("feed has no price")
}

func (x *Indexer) get(ctx context.Context, u string) (io.ReadCloser, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	resp, err := x.client.Do(req)
	if err != nil {
		return nil, err
	}

	switch resp.StatusCode {
	case http.StatusOK:
		return resp.Body, nil
	case http.StatusNotFound, http.StatusForbidden:
		// S3 replies with either of these for a missing key
		err = errNotOffered
	default:
		err = fmt.Errorf("unexpected status %s", resp.Status)
	}
	resp.Body.Close()
	return nil, err
}

// writeFile replaces filename atomically, so a crash can't leave half a file
func writeFile(filename string, data []byte) error {
	tmp := filename + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, filename)
}
