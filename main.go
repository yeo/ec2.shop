package main

import (
	"context"
	"errors"
	"html/template"
	"io"
	"log/slog"
	"net/http"
	"os"
	"time"

	"github.com/labstack/echo/v4"
	"github.com/labstack/echo/v4/middleware"

	"github.com/yeo/ec2shop/finder"
	"github.com/yeo/ec2shop/finder/common"
	"github.com/yeo/ec2shop/indexer"
)

type Template struct {
	templates *template.Template
}

func (t *Template) Render(w io.Writer, name string, data interface{}, c echo.Context) error {

	// Add global methods if data is a map
	if viewContext, isMap := data.(map[string]interface{}); isMap {
		viewContext["reverse"] = c.Echo().Reverse
	}

	return t.templates.ExecuteTemplate(w, name, data)
}

var (
	logger *slog.Logger
	e      *echo.Echo

	bindTo string
	// how often to re-index ec2 price from AWS, 0 disables it
	indexInterval time.Duration
	debug         bool

	priceFinder *finder.PriceFinder
)

func loadEnv() {
	logger = slog.New(slog.NewTextHandler(os.Stderr, nil))
	debug = os.Getenv("DEBUG") == "1"

	bindTo = os.Getenv("BIND_TO")
	if bindTo == "" {
		bindTo = "127.0.0.1:6001"
	}

	if v := os.Getenv("INDEX_INTERVAL"); v != "" {
		var err error
		if indexInterval, err = time.ParseDuration(v); err != nil || indexInterval < 0 {
			logger.Error("INDEX_INTERVAL must be a duration such as 24h", "value", v)
			os.Exit(1)
		}
	}

	// Echo instance
	e = echo.New()

	if err := common.LoadRegions(); err != nil {
		panic(err)
	}

	priceFinder = finder.New()
	priceFinder.Discover()

	t := &Template{
		templates: template.Must(template.ParseGlob("views/*.html")),
	}
	e.Renderer = t

}

func setupRouter() {
	// Middleware
	e.Use(middleware.Logger())
	e.Use(middleware.Recover())
	e.Static("/static", "static")

	// Routes
	e.GET("/", GetPriceHandler(debug, priceFinder))
	e.GET("/:svc", GetPriceHandler(debug, priceFinder))
	e.GET("/:svc/", GetPriceHandler(debug, priceFinder))
}

const ec2DataDir = "./data/ec2"

// runIndex downloads the latest regions, instance types and prices once
func runIndex() error {
	if err := common.LoadRegions(); err != nil {
		return err
	}
	return indexer.New(ec2DataDir).Run(context.Background(), common.Regions())
}

// keepIndexing refreshes the data right away then on every interval, and swaps it
// into the running server
func keepIndexing(p *finder.PriceFinder, interval time.Duration) {
	for {
		wait := interval
		if err := runIndex(); err != nil {
			logger.Error("index is incomplete, will retry", "error", err)
			wait = min(interval, time.Hour)
		}
		// Even after a partial failure, what was downloaded is usable
		p.ReloadEC2()
		time.Sleep(wait)
	}
}

func main() {
	// `ec2shop index` refreshes ./data/ec2 and exits
	if len(os.Args) > 1 && os.Args[1] == "index" {
		if err := runIndex(); err != nil {
			slog.Error("index failed", "error", err)
			os.Exit(1)
		}
		return
	}

	loadEnv()
	setupRouter()

	if indexInterval > 0 {
		go keepIndexing(priceFinder, indexInterval)
	}

	e.Logger.Fatal(e.Start(bindTo))
}

func GetPriceHandler(debug bool, p *finder.PriceFinder) func(echo.Context) error {
	ts := time.Now()

	return func(c echo.Context) error {
		if debug {
			ts = time.Now()

			e.Renderer = &Template{
				templates: template.Must(template.ParseGlob("views/*.html")),
			}
		}

		awsSvc := c.Param("svc")
		if awsSvc == "" {
			awsSvc = "ec2"
		}

		// If user not select, default to us-east1
		currentRegion := "us-east-1"
		if region := c.QueryParam("region"); region != "" {
			currentRegion = region
		}

		if !debug {
			c.Response().Header().Set("Cache-Control", "public, max-age=300, stale-while-revalidate=60, stale-if-error=10800")
		}

		prices := p.SearchPriceFromRequest(c)

		if prices == nil {
			return errors.New("Invalid region")
		}

		if IsJson(c) {
			return prices.RenderJSON(c)
		}

		if IsText(c) {
			return prices.RenderText(c)
		}

		regions := common.Regions()
		return c.Render(http.StatusOK, "index.html", map[string]interface{}{
			"ts":                ts,
			"priceData":         prices,
			"currentRegion":     currentRegion,
			"regions":           regions.IDs,
			"regionIDToNames":   regions.IDToNames,
			"svc":               awsSvc,
			"availableServices": finder.AvailableServices,
		})
	}
}
