package wfp

import (
	"strings"
	"testing"
)

func TestTheForwardingGUIDsAreTheSDKs(t *testing.T) {
	for _, c := range []struct {
		name string
		got  string
		want string
	}{
		{"FWPM_LAYER_IPFORWARD_V4", cFWPM_LAYER_IPFORWARD_V4.String(), "{a82acc24-4ee1-4ee1-b465-fd1d25cb10a4}"},
		{"FWPM_LAYER_IPFORWARD_V6", cFWPM_LAYER_IPFORWARD_V6.String(), "{7b964818-19c7-493a-b71f-832c3684d28c}"},
		{"FWPM_CONDITION_IP_ARRIVAL_INTERFACE", cFWPM_CONDITION_IP_ARRIVAL_INTERFACE.String(), "{618a9b6d-386b-4136-ad6e-b51587cfb1cd}"},
		{"FWPM_CONDITION_IP_NEXTHOP_INTERFACE", cFWPM_CONDITION_IP_NEXTHOP_INTERFACE.String(), "{93ae8f5b-7f6f-4719-98c8-14e97429ef04}"},
		{"FWPM_CONDITION_IP_PHYSICAL_ARRIVAL_INTERFACE", cFWPM_CONDITION_IP_PHYSICAL_ARRIVAL_INTERFACE.String(), "{da50d5c8-fa0d-4c89-b032-6e62136d1e96}"},
		{"FWPM_CONDITION_IP_PHYSICAL_NEXTHOP_INTERFACE", cFWPM_CONDITION_IP_PHYSICAL_NEXTHOP_INTERFACE.String(), "{f09bd5ce-5150-48be-b098-c25152fb1f92}"},
	} {
		if !strings.EqualFold(c.got, c.want) {
			t.Errorf("%s = %s, want %s", c.name, c.got, c.want)
		}
	}
}
