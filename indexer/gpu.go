package indexer

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/yeo/ec2shop/finder/ec2"
)

type product struct {
	Attributes struct {
		InstanceType string `json:"instanceType"`
		GPU          string `json:"gpu"`
		GPUMemory    string `json:"gpuMemory"`
	} `json:"attributes"`
}

// indexGPU stores the accelerator count and memory of every instance type. The
// price feed doesn't have them, only the much bigger offer file does.
func (x *Indexer) indexGPU(ctx context.Context) error {
	gpus := make(map[string]*ec2.GPUInfo)

	for _, region := range gpuRegions {
		if err := x.scanOffer(ctx, region, gpus); err != nil {
			return fmt.Errorf("%s: %w", region, err)
		}
	}
	if len(gpus) == 0 {
		return errors.New("no gpu found in offer files")
	}

	data, err := json.MarshalIndent(gpus, "", "  ")
	if err != nil {
		return err
	}
	return writeFile(filepath.Join(x.Dir, ec2.IndexedGPUFile), data)
}

func (x *Indexer) scanOffer(ctx context.Context, region string, gpus map[string]*ec2.GPUInfo) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()

	body, err := x.get(ctx, x.OfferURL+"/"+region+"/index.json")
	if err != nil {
		return err
	}
	// Closing early drops the connection, skipping the bulk of the file
	defer body.Close()

	return parseProducts(body, gpus)
}

// parseProducts streams the "products" object, holding one product in memory at
// a time, and stops there. The rest of the file is price terms we don't need.
func parseProducts(r io.Reader, gpus map[string]*ec2.GPUInfo) error {
	dec := json.NewDecoder(r)
	if _, err := dec.Token(); err != nil {
		return err
	}

	for dec.More() {
		key, err := dec.Token()
		if err != nil {
			return err
		}
		if key != "products" {
			var skip json.RawMessage
			if err := dec.Decode(&skip); err != nil {
				return err
			}
			continue
		}

		if _, err := dec.Token(); err != nil {
			return err
		}
		for dec.More() {
			if _, err := dec.Token(); err != nil {
				return err
			}
			var p product
			if err := dec.Decode(&p); err != nil {
				return err
			}
			addGPU(p, gpus)
		}
		// More also returns false on a read error, Token tells them apart
		_, err = dec.Token()
		return err
	}
	return errors.New("offer file has no products")
}

func addGPU(p product, gpus map[string]*ec2.GPUInfo) {
	a := p.Attributes
	// Dedicated hosts are listed as a bare family, such as "g6"
	if !strings.Contains(a.InstanceType, ".") {
		return
	}
	core, err := strconv.ParseFloat(a.GPU, 64)
	if err != nil || core <= 0 {
		return
	}

	info, ok := gpus[a.InstanceType]
	if !ok {
		info = &ec2.GPUInfo{Core: core}
		gpus[a.InstanceType] = info
	}
	// Only some of the products of a type carry the memory, e.g. "640 GB HBM3"
	if info.Mem == 0 {
		amount, unit, _ := strings.Cut(a.GPUMemory, " ")
		if mem, err := strconv.Atoi(strings.ReplaceAll(amount, ",", "")); err == nil {
			info.Mem, info.MemUnit = mem, unit
		}
	}
}
