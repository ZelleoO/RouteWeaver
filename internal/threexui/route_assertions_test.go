package threexui

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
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


func TestCaptureAndVerifyRouteBaseline(t *testing.T) {
	outbound := "vpn"
	var outboundMu sync.RWMutex
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/panel/api/xray/routeTest" { http.NotFound(w,r); return }
		if err:=r.ParseForm();err!=nil { http.Error(w,"bad form",400); return }
		outboundMu.RLock()
		currentOutbound := outbound
		outboundMu.RUnlock()
		_ = json.NewEncoder(w).Encode(map[string]any{
			"success":true,
			"obj":map[string]any{"matched":true,"outboundTag":currentOutbound,"groupTags":[]string{"selector-a"}},
		})
	}))
	defer server.Close()
	client,err:=NewClient(server.URL,"token",server.Client())
	if err!=nil{t.Fatal(err)}
	assertions:=[]RouteAssertion{{Domain:"vpn.example.net",Port:443,Network:"tcp",ExpectedOutboundTag:"vpn"}}
	baseline,err:=CaptureRouteBaseline(context.Background(),client,assertions)
	if err!=nil{t.Fatal(err)}
	if len(baseline)!=1||!baseline[0].Result.Matched||baseline[0].Result.OutboundTag!="vpn"{
		t.Fatalf("unexpected baseline: %+v",baseline)
	}
	if err:=VerifyRouteBaseline(context.Background(),client,baseline);err!=nil{t.Fatalf("unchanged baseline rejected: %v",err)}
	outboundMu.Lock()
	outbound="direct"
	outboundMu.Unlock()
	if err:=VerifyRouteBaseline(context.Background(),client,baseline);err==nil||!strings.Contains(err.Error(),"route baseline 1 changed"){
		t.Fatalf("changed route baseline was accepted: %v",err)
	}
}

func TestCaptureRouteBaselineRejectsUnmatchedAPIResultShape(t *testing.T) {
	server:=httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){
		_ = json.NewEncoder(w).Encode(map[string]any{"success":true,"obj":map[string]any{"matched":false,"outboundTag":"unexpected"}})
	}))
	defer server.Close()
	client,err:=NewClient(server.URL,"token",server.Client())
	if err!=nil{t.Fatal(err)}
	_,err=CaptureRouteBaseline(context.Background(),client,[]RouteAssertion{{Domain:"example.org",ExpectedOutboundTag:"direct"}})
	if err==nil||!strings.Contains(err.Error(),"route test returned an outbound tag without a matching rule"){
		t.Fatalf("invalid baseline API response accepted: %v",err)
	}
}
