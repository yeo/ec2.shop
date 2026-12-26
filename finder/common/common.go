package common

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/ioutil"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/labstack/echo/v4"
)

// RegionSet is an immutable snapshot of the regions AWS currently offers
type RegionSet struct {
	ByName    map[string]*Region
	IDToNames map[string]string
	// IDs is sorted, US regions first
	IDs []string
}

var regions atomic.Pointer[RegionSet]

// Regions returns the last loaded snapshot, it is safe for concurrent use
func Regions() *RegionSet {
	if r := regions.Load(); r != nil {
		return r
	}
	return &RegionSet{}
}

type Region struct {
	Name      string `json:"name"`
	ID        string `json:"code"`
	Type      string `json:"type"`
	Label     string `json:"label"`
	Continent string `json:"continent"`
}

type AwsSvc struct {
	Name string
	Code string
}

type SearchResult interface {
	RenderJSON(echo.Context) error
	RenderText(echo.Context) error
}
type Inventory interface {
	GetAttribute() *PriceAttribute
	GetAttb(string) float64
}

type PriceByInstanceType[T Inventory] map[string]T

// LoadRegions fetches the region <-> name mapping. It can be called again to pick
// up new regions; on error the previous snapshot stays.
func LoadRegions() error {
	client := &http.Client{
		Timeout: 30 * time.Second,
	}
	resp, err := client.Get(fmt.Sprintf("https://b0.p.awsstatic.com/locations/1.0/aws/current/locations.json?timestamp=%d", time.Now().Unix()))
	if err != nil {
		return err
	}

	defer resp.Body.Close()

	body, err := ioutil.ReadAll(resp.Body)
	if err != nil {
		return err
	}

	var regionData map[string]*Region
	err = json.Unmarshal(body, &regionData)
	if err != nil {
		return err
	}

	if len(regionData) == 0 {
		return errors.New("region feed is empty")
	}

	set := &RegionSet{
		ByName:    make(map[string]*Region),
		IDToNames: make(map[string]string),
	}
	for k, v := range regionData {
		set.IDs = append(set.IDs, v.ID)
		set.ByName[k] = &Region{
			Name:      v.Name,
			ID:        v.ID,
			Type:      v.Type,
			Label:     v.Label,
			Continent: v.Continent,
		}
		set.IDToNames[v.ID] = v.Name
	}

	slices.SortFunc(set.IDs, func(r1, r2 string) int {
		if strings.HasPrefix(r1, "us-") && strings.HasPrefix(r2, "us-") {
			if r1 < r2 {
				return -1
			} else if r1 == r2 {
				return 0
			} else {
				return 1
			}
		}
		if strings.HasPrefix(r1, "us-") {
			return -1
		}

		if strings.HasPrefix(r2, "us-") {
			return 1
		}

		if r1 < r2 {
			return -1
		} else if r1 == r2 {
			return 0
		} else {
			return 1
		}

	})
	regions.Store(set)
	return nil
}
