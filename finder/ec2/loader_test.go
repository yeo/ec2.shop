package ec2

import (
	"testing"

	"github.com/yeo/ec2shop/finder/common"
)

func TestPricesByType(t *testing.T) {
	got := pricesByType(common.PriceMap{
		// AWS keys prices by either name or rate code, and can list both
		"z9 large New Region Linux":                   {InstanceType: "z9.large", Price: "1.5"},
		"QBeQIz5EC65LunR70AcZ80PYCTFg2DfGP6qBy9ziYy4": {InstanceType: "z9.large", Price: "1.5"},
		"WJqLPmPFHnK1a7AjOKDYPA4vxe_FEujeDnCOG3XVr5k": {InstanceType: "z9.metal", Price: "3"},
		"unknown": {Price: "9"},
		"empty":   nil,
	})

	if len(got) != 2 || got["z9.large"] == nil || got["z9.metal"] == nil {
		t.Fatalf("got %v", got)
	}
	if got["z9.large"].Price != 1.5 || got["z9.metal"].Price != 3 {
		t.Errorf("wrong price: %v, %v", got["z9.large"].Price, got["z9.metal"].Price)
	}
}
