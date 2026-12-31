package ec2

import (
	"encoding/json"
	"fmt"
	"io/ioutil"
	"maps"
	"strconv"
	"strings"
	"sync/atomic"

	"github.com/yeo/ec2shop/finder/common"
)

// IndexedGPUFile is written next to the price files by the indexer
const IndexedGPUFile = "gpu.json"

var gpuDetail atomic.Pointer[map[string]*GPUInfo]

func gpuFor(instanceType string) (*GPUInfo, bool) {
	all := gpuDetail.Load()
	if all == nil {
		return nil, false
	}
	gpu, ok := (*all)[instanceType]
	return gpu, ok
}

// LoadGPU loads what the indexer found, then the curated file on top of it. The
// curated one has model names, and is right where AWS isn't: p5en is published
// with the memory of a single GPU.
func LoadGPU() {
	merged := make(map[string]*GPUInfo)
	indexed, _ := LoadGPUInfo("./data/ec2/" + IndexedGPUFile)
	maps.Copy(merged, indexed)

	curated, err := LoadGPUInfo("./data/gpu/gpu.json")
	if err != nil {
		fmt.Println("cannot load curated gpu data", err)
	}
	maps.Copy(merged, curated)

	// AWS doesn't publish the model, but a family shares the same one
	types := make(map[string]string)
	for id, gpu := range curated {
		family, _, _ := strings.Cut(id, ".")
		types[family] = gpu.Type
	}
	for id, gpu := range merged {
		if gpu.Type == "" {
			family, _, _ := strings.Cut(id, ".")
			gpu.Type = types[family]
		}
	}

	gpuDetail.Store(&merged)
}

func LoadPriceForType(r, generation string) map[string]*Price {
	filename := "./data/ec2/" + r + "-" + generation + ".json"
	priceList, err := common.LoadPriceJsonManifest(filename)
	if err != nil {
		return map[string]*Price{}
	}

	itemPrices := make(map[string]*Price)
	// return price data is a 2 nested map like this
	for _, regionalPriceItems := range priceList.Regions {
		maps.Copy(itemPrices, pricesByType(regionalPriceItems))
	}

	return itemPrices
}

// pricesByType indexes prices by instance type. The key AWS uses is not
// reliable: the same price is listed under both "r7g metal ..." and an opaque
// rate code.
func pricesByType(items common.PriceMap) map[string]*Price {
	prices := make(map[string]*Price)
	for key, item := range items {
		if item == nil || item.InstanceType == "" {
			fmt.Println("skip price without instance type", key)
			continue
		}
		item.Build()

		price := &Price{
			ID:        item.InstanceType,
			Attribute: item,
		}
		price.Price, _ = strconv.ParseFloat(item.Price, 64)

		prices[price.ID] = price
	}

	return prices
}

func Discover(r string) map[string]*Price {
	regionalPrice := make(map[string]*Price)
	// build up a base array with server spec and on-demand price
	// this map hold all kind of servers including previous gen
	for _, generation := range []string{"ondemand", "previousgen-ondemand"} {
		onDemandPrice := LoadPriceForType(r, generation)
		maps.Copy(regionalPrice, onDemandPrice)
	}

	for id, reseveredPrice := range LoadPriceForType(r, "reservedinstance-1y") {
		if _, ok := regionalPrice[id]; ok == true {
			regionalPrice[id].Reserved1y = reseveredPrice.Price
		} else {
			fmt.Println("server has reserver data but not found in on-demand", id)
		}
	}

	for id, reseveredPrice := range LoadPriceForType(r, "reservedinstance-3y") {
		if _, ok := regionalPrice[id]; ok == true {
			regionalPrice[id].Reserved3y = reseveredPrice.Price
		} else {
			fmt.Println("server has reserver data but not found in on-demand", id)
		}
	}

	for id, reseveredPrice := range LoadPriceForType(r, "reservedinstance-convertible-1y") {
		if _, ok := regionalPrice[id]; ok == true {
			regionalPrice[id].Reserved1yConveritble = reseveredPrice.Price
		} else {
			fmt.Println("server has reserver data but not found in on-demand", id)
		}
	}

	for id, reseveredPrice := range LoadPriceForType(r, "reservedinstance-convertible-3y") {
		if _, ok := regionalPrice[id]; ok == true {
			regionalPrice[id].Reserved3yConveritble = reseveredPrice.Price
		} else {
			fmt.Println("server has reserver data but not found in on-demand", id)
		}
	}
	// TODO: Add other item such as reverse
	// go p.SpotPriceFinder.Run()

	return regionalPrice
}

type GPUInfo struct {
	// Core can be a fraction, g6f.large has 1/8 of a GPU
	Core    float64 `json:"core"`
	Type    string  `json:"type"`
	Mem     int     `json:"mem"`
	MemUnit string  `json:"mem_unit"`
}

func LoadGPUInfo(filename string) (map[string]*GPUInfo, error) {
	gpuInfo := make(map[string]*GPUInfo)

	data, err := ioutil.ReadFile(filename)
	if err != nil {
		return nil, err
	}

	if err := json.Unmarshal(data, &gpuInfo); err != nil {
		return nil, err
	}

	return gpuInfo, nil
}
