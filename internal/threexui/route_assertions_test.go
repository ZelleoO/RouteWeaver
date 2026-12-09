package threexui

import (
	"strings"
	"testing"
)

const assertionTemplate = `{"outbounds":[{"tag":"direct"},{"tag":"vpn"}]}`

func TestValidateRouteAssertionsForTemplate(t *testing.T) {
	valid := []RouteAssertion{
		{Domain:"vpn.example.net",Port:443,Network:"tcp",ExpectedOutboundTag:"vpn"},
		{IP:"2001:db8::1",Port:443,Network:"udp",ExpectedOutboundTag:"direct"},
	}
	if err:=ValidateRouteAssertionsForTemplate(valid,[]byte(assertionTemplate));err!=nil{t.Fatal(err)}
}

func TestValidateRouteAssertionsRejectsInvalidChecks(t *testing.T) {
	for _,tc:=range []struct{name string; assertion RouteAssertion; want string}{
		{name:"missing destination",assertion:RouteAssertion{ExpectedOutboundTag:"vpn"},want:"exactly one"},
		{name:"both destinations",assertion:RouteAssertion{Domain:"example.org",IP:"192.0.2.1",ExpectedOutboundTag:"vpn"},want:"exactly one"},
		{name:"invalid domain",assertion:RouteAssertion{Domain:"https://example.org/path",ExpectedOutboundTag:"vpn"},want:"invalid domain"},
		{name:"invalid IP",assertion:RouteAssertion{IP:"not-an-ip",ExpectedOutboundTag:"vpn"},want:"invalid IP"},
		{name:"invalid network",assertion:RouteAssertion{Domain:"example.org",Network:"icmp",ExpectedOutboundTag:"vpn"},want:"network"},
		{name:"missing outbound",assertion:RouteAssertion{Domain:"example.org",ExpectedOutboundTag:"missing"},want:"missing outbound tag"},
		{name:"missing expected tag",assertion:RouteAssertion{Domain:"example.org"},want:"expectedOutboundTag"},
	}{
		t.Run(tc.name,func(t *testing.T){
			err:=ValidateRouteAssertionsForTemplate([]RouteAssertion{tc.assertion},[]byte(assertionTemplate))
			if err==nil||!strings.Contains(err.Error(),tc.want){t.Fatalf("expected %q validation error, got %v",tc.want,err)}
		})
	}
}

func TestValidateRouteAssertionsEnforcesCountLimit(t *testing.T) {
	checks:=make([]RouteAssertion,maxRouteAssertions+1)
	for i:=range checks { checks[i]=RouteAssertion{Domain:"example.org",ExpectedOutboundTag:"vpn"} }
	if err:=ValidateRouteAssertionsForTemplate(checks,[]byte(assertionTemplate));err==nil||!strings.Contains(err.Error(),"count exceeds"){
		t.Fatalf("expected count limit error, got %v",err)
	}
}
