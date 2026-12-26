package finder

import (
	"sync"
	"sync/atomic"

	"github.com/labstack/echo/v4"

	"github.com/yeo/ec2shop/finder/common"
	"github.com/yeo/ec2shop/finder/common/activestandby"
	"github.com/yeo/ec2shop/finder/common/multiaz"
	"github.com/yeo/ec2shop/finder/common/simpleri"
	"github.com/yeo/ec2shop/finder/ebs"
	"github.com/yeo/ec2shop/finder/es"
	"github.com/yeo/ec2shop/finder/mq"
	"github.com/yeo/ec2shop/finder/msk"
	"github.com/yeo/ec2shop/finder/redshift"

	"github.com/yeo/ec2shop/finder/ec2"
	"github.com/yeo/ec2shop/finder/elasticache"
	"github.com/yeo/ec2shop/finder/rds"
)

type PriceByService struct {
	EC2 common.PriceByInstanceType[*ec2.Price]

	//RDS        rds.PriceByInstanceType
	RDS        common.PriceByInstanceType[*multiaz.Price]
	RDSMariaDB common.PriceByInstanceType[*multiaz.Price]
	RDSMySQL   common.PriceByInstanceType[*multiaz.Price]

	// Elasticache
	Elasticache common.PriceByInstanceType[*simpleri.Price]

	Opensearch common.PriceByInstanceType[*simpleri.Price]
	Redshift   common.PriceByInstanceType[*simpleri.Price]

	ActiveMQ common.PriceByInstanceType[*activestandby.Price]
	RabbitMQ common.PriceByInstanceType[*activestandby.Price]

	MSK common.PriceByInstanceType[*activestandby.Price]
	EBS common.PriceByInstanceType[*activestandby.Price]
}

type PriceFinder struct {
	// Replaced as a whole on reload, never modified once stored
	regions atomic.Pointer[map[string]*PriceByService]
}

var AvailableServices = []common.AwsSvc{
	common.AwsSvc{
		Code: "ec2",
		Name: "EC2",
	},
	common.AwsSvc{
		Code: "rds",
		Name: "RDS Postgres",
	},
	common.AwsSvc{
		Code: "rds-mysql",
		Name: "RDS MySQL",
	},
	common.AwsSvc{
		Code: "rds-mariadb",
		Name: "RDS MariaDB",
	},
	common.AwsSvc{
		Code: "elasticache",
		Name: "Elasticache",
	},
	common.AwsSvc{
		Code: "opensearch",
		Name: "Opensearch",
	},
	common.AwsSvc{
		Code: "redshift",
		Name: "Redshift",
	},
	common.AwsSvc{
		Code: "rabbitmq",
		Name: "RabbitMQ",
	},
	common.AwsSvc{
		Code: "activemq",
		Name: "ActiveMQ",
	},
	common.AwsSvc{
		Code: "msk",
		Name: "MSK",
	},
	common.AwsSvc{
		Code: "ebs",
		Name: "EBS",
	},
}

func New() *PriceFinder {
	return &PriceFinder{}
}

// Discover loads price from db for all regions
func (p *PriceFinder) Discover() {
	p.load(nil)

	go ec2.MonitorSpot()
}

// ReloadEC2 re-reads EC2 price from db while serving requests. Other services are
// kept as is, except for new regions where everything is loaded.
func (p *PriceFinder) ReloadEC2() {
	p.load(*p.regions.Load())
}

func (p *PriceFinder) load(current map[string]*PriceByService) {
	ec2.LoadGPU()

	next := make(map[string]*PriceByService)
	for _, r := range common.Regions().IDs {
		next[r] = &PriceByService{}
	}

	var wg sync.WaitGroup
	for r, svc := range next {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if loaded, ok := current[r]; ok {
				*svc = *loaded
			} else {
				discoverOthers(svc, r)
			}
			svc.EC2 = ec2.Discover(r)
		}()
	}
	wg.Wait()

	p.regions.Store(&next)
}

// discoverOthers loads price for all supported services but EC2
func discoverOthers(svc *PriceByService, r string) {
	svc.RDS = rds.Discover("rds-postgresql", r)
	svc.RDSMariaDB = rds.Discover("rds-mariadb", r)
	svc.RDSMySQL = rds.Discover("rds-mysql", r)

	svc.Elasticache = elasticache.Discover("Redis", r)
	svc.Opensearch = es.Discover(r)
	svc.Redshift = redshift.Discover(r)

	svc.RabbitMQ = mq.Discover("RabbitMQ", r)
	svc.ActiveMQ = mq.Discover("ActiveMQ", r)

	svc.MSK = msk.Discover("msk", r)

	svc.EBS = ebs.Discover("ebs", r)
}

func (p *PriceFinder) SearchPriceFromRequest(c echo.Context) common.SearchResult {
	requestRegion := c.QueryParam("region")
	if requestRegion == "" {
		requestRegion = c.QueryParam("r")
	}

	if requestRegion == "" {
		requestRegion = "us-east-1"
	}

	awsSvc := c.Param("svc")
	if awsSvc == "" {
		awsSvc = "ec2"
	}

	prices, ok := (*p.regions.Load())[requestRegion]
	if !ok {
		return nil
	}

	keywords := common.ParseSearchTerm(c.QueryParam("filter"))
	sorters := common.ParseSortTerm(c.QueryParam("sort"))

	switch awsSvc {
	case "rds":
		return multiaz.SearchResult(common.PriceFromRequest[*multiaz.Price](prices.RDS, requestRegion, keywords, sorters))
	case "rds-mariadb":
		return multiaz.SearchResult(common.PriceFromRequest[*multiaz.Price](prices.RDSMariaDB, requestRegion, keywords, sorters))
	case "rds-mysql":
		return multiaz.SearchResult(common.PriceFromRequest[*multiaz.Price](prices.RDSMySQL, requestRegion, keywords, sorters))

	case "elasticache":
		return simpleri.SearchResult(common.PriceFromRequest[*simpleri.Price](prices.Elasticache, requestRegion, keywords, sorters))

	case "redshift":
		return simpleri.SearchResult(common.PriceFromRequest[*simpleri.Price](prices.Redshift, requestRegion, keywords, sorters))

	case "activemq":
		return activestandby.SearchResult(common.PriceFromRequest[*activestandby.Price](prices.ActiveMQ, requestRegion, keywords, sorters))

	case "rabbitmq":
		return activestandby.SearchResult(common.PriceFromRequest[*activestandby.Price](prices.RabbitMQ, requestRegion, keywords, sorters))

	case "msk":
		return activestandby.SearchResult(common.PriceFromRequest[*activestandby.Price](prices.MSK, requestRegion, keywords, sorters))

	case "opensearch":
		return simpleri.SearchResult(common.PriceFromRequest[*simpleri.Price](prices.Opensearch, requestRegion, keywords, sorters))

	case "ebs":
		return activestandby.SearchResult(common.PriceFromRequest[*activestandby.Price](prices.EBS, requestRegion, keywords, sorters))

	}

	return ec2.PriceFromRequest(prices.EC2, requestRegion, keywords, sorters)
}
