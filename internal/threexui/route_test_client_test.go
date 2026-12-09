package threexui

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestTestRouteCallsLiveXrayRouteTestAPI(t *testing.T) {
	server, httpClient := newPanelServer(t, http.StatusOK, map[string]any{
		"success": true,
		"obj": map[string]any{"matched":true,"outboundTag":"vpn-exit","groupTags":[]string{"proxy-group"}},
	}, func(r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/prefix/panel/api/xray/routeTest" { t.Errorf("unexpected request %s %s",r.Method,r.URL.Path) }
		if r.Header.Get("Authorization") != "Bearer route-token" { t.Error("missing bearer token") }
		if err:=r.ParseForm();err!=nil { t.Errorf("parse form: %v",err) }
		for key,want:=range map[string]string{"domain":"blocked.example","port":"443","network":"udp","inboundTag":"in-test"} {
			if got:=r.Form.Get(key);got!=want { t.Errorf("%s=%q want %q",key,got,want) }
		}
	})
	client,err:=NewClient(server.URL+"/prefix","route-token",httpClient);if err!=nil{t.Fatal(err)}
	got,err:=client.TestRoute(context.Background(),RouteTestRequest{InboundTag:"in-test",Domain:"blocked.example",Port:443,Network:"udp"})
	if err!=nil{t.Fatal(err)}
	if !got.Matched||got.OutboundTag!="vpn-exit"||len(got.GroupTags)!=1||got.GroupTags[0]!="proxy-group"{t.Fatalf("unexpected result: %+v",got)}
}

func TestTestRouteReportsDefaultWhenNoRuleMatches(t *testing.T) {
	server,httpClient:=newPanelServer(t,http.StatusOK,map[string]any{"success":true,"obj":map[string]any{"matched":false}},nil)
	client,err:=NewClient(server.URL,"token",httpClient);if err!=nil{t.Fatal(err)}
	got,err:=client.TestRoute(context.Background(),RouteTestRequest{IP:"192.0.2.1"})
	if err!=nil{t.Fatal(err)}
	if got.Matched||got.OutboundTag!=""{t.Fatalf("unexpected default result: %+v",got)}
}

func TestTestRouteRejectsUnsafeInputAndMalformedResponses(t *testing.T) {
	for _,tc:=range []struct{name string; input RouteTestRequest; response any}{
		{name:"missing destination",input:RouteTestRequest{}},
		{name:"bad network",input:RouteTestRequest{Domain:"example.org",Network:"icmp"}},
		{name:"bad port",input:RouteTestRequest{Domain:"example.org",Port:65536}},
		{name:"invalid matched result",input:RouteTestRequest{Domain:"example.org"},response:map[string]any{"success":true,"obj":map[string]any{"matched":true}}},
		{name:"tag without match",input:RouteTestRequest{Domain:"example.org"},response:map[string]any{"success":true,"obj":map[string]any{"matched":false,"outboundTag":"vpn"}}},
	}{
		t.Run(tc.name,func(t *testing.T){
			requests:=0
			server,httpClient:=newPanelServer(t,http.StatusOK,tc.response,func(*http.Request){requests++})
			client,err:=NewClient(server.URL,"token",httpClient);if err!=nil{t.Fatal(err)}
			_,err=client.TestRoute(context.Background(),tc.input)
			if err==nil{t.Fatal("invalid route test accepted")}
			if tc.response==nil&&requests!=0{t.Fatalf("invalid input made %d network calls",requests)}
		})
	}
}

func TestTestRouteRejectsAPIAndHTTPFailures(t *testing.T) {
	for _,tc:=range []struct{name string; status int; envelope any}{
		{name:"unauthorized",status:http.StatusUnauthorized,envelope:map[string]any{"success":false}},
		{name:"API error",status:http.StatusOK,envelope:map[string]any{"success":false,"msg":"sensitive panel detail"}},
		{name:"invalid JSON",status:http.StatusOK,envelope:strings.NewReader("{")},
	}{
		t.Run(tc.name,func(t *testing.T){
			var envelope any=tc.envelope
			if reader,ok:=envelope.(*strings.Reader);ok{var raw json.RawMessage;_ = json.Unmarshal([]byte(reader.String()),&raw);envelope=map[string]any{"success":false}}
			server,httpClient:=newPanelServer(t,tc.status,envelope,nil)
			client,err:=NewClient(server.URL,"token",httpClient);if err!=nil{t.Fatal(err)}
			_,err=client.TestRoute(context.Background(),RouteTestRequest{Domain:"example.org"})
			if err==nil{t.Fatal("failure accepted")}
			if strings.Contains(err.Error(),"sensitive panel detail"){t.Fatal("server error leaked")}
		})
	}
}
