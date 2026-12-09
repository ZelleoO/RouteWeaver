package trafficprobe

import (
	"context"
	"fmt"
		"crypto/x509"
	"encoding/binary"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func startSOCKSFixture(t *testing.T, destination string, expectDomain ...bool) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil { t.Fatal(err) }
	t.Cleanup(func(){ _ = listener.Close() })
	var connections atomic.Int32
	go func(){
		for {
			client, err := listener.Accept()
			if err != nil { return }
			connections.Add(1)
			go func(){
				defer client.Close()
				var greeting [2]byte
				if _,err:=io.ReadFull(client,greeting[:]);err!=nil{return}
				methods:=make([]byte,int(greeting[1]))
				if _,err:=io.ReadFull(client,methods);err!=nil{return}
				if _,err:=client.Write([]byte{0x05,0x00});err!=nil{return}
				var header [4]byte
				if _,err:=io.ReadFull(client,header[:]);err!=nil{return}
				var host string
				if len(expectDomain) > 0 && expectDomain[0] && header[3] != 0x03 {
					return
				}
				switch header[3] {
				case 0x01:
					var raw [4]byte
					if _,err:=io.ReadFull(client,raw[:]);err!=nil{return}
					host=net.IP(raw[:]).String()
				case 0x04:
					var raw [16]byte
					if _,err:=io.ReadFull(client,raw[:]);err!=nil{return}
					host=net.IP(raw[:]).String()
				case 0x03:
					var size [1]byte
					if _,err:=io.ReadFull(client,size[:]);err!=nil{return}
					raw:=make([]byte,int(size[0]))
					if _,err:=io.ReadFull(client,raw);err!=nil{return}
					host=string(raw)
				default:return
				}
				var portRaw [2]byte
				if _,err:=io.ReadFull(client,portRaw[:]);err!=nil{return}
				port:=binary.BigEndian.Uint16(portRaw[:])
				if destination!="" { host=destination }
				upstream,err:=net.DialTimeout("tcp",net.JoinHostPort(host,strconv.Itoa(int(port))),2*time.Second)
				if err!=nil {
					_,_=client.Write([]byte{0x05,0x05,0x00,0x01,0,0,0,0,0,0})
					return
				}
				defer upstream.Close()
				if _,err:=client.Write([]byte{0x05,0x00,0x00,0x01,127,0,0,1,0,0});err!=nil{return}
				done:=make(chan struct{},2)
				go func(){_,_=io.Copy(upstream,client);done<-struct{}{}}()
				go func(){_,_=io.Copy(client,upstream);done<-struct{}{}}()
				<-done
			}()
		}
	}()
	return listener.Addr().String()
}

func TestHTTPSViaSOCKSCompletesVerifiedTLSAndHTTPExchange(t *testing.T) {
	var requests atomic.Int32
	server:=httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){
		requests.Add(1)
		if r.URL.Path!="/health" { http.NotFound(w,r);return }
		w.Header().Set("Content-Type","text/plain")
		_,_=io.WriteString(w,"routeweaver-healthy")
	}))
	defer server.Close()
	serverURL:=server.URL
	proxy:=startSOCKSFixture(t,"",false)
	rootPool:=server.Client().Transport.(*http.Transport).TLSClientConfig.RootCAs
	result,err:=HTTPSViaSOCKS(context.Background(),proxy,HTTPSProbe{
		URL:serverURL+"/health",ExpectedStatus:http.StatusOK,
		ExpectedBodyContains:"routeweaver-healthy",Timeout:5*time.Second,RootCAs:rootPool,
	})
	if err!=nil { t.Fatal(err) }
	if result.StatusCode!=http.StatusOK||result.TLSVersion==""||result.PeerSubject==""||result.Duration<=0 {
		t.Fatalf("incomplete probe evidence: %+v",result)
	}
	if requests.Load()!=1 { t.Fatalf("HTTPS endpoint requests=%d, want 1",requests.Load()) }
}

func TestDialSOCKS5PreservesDestinationHostname(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()

	serverErr := make(chan error, 1)
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			serverErr <- err
			return
		}
		defer conn.Close()

		var greeting [3]byte
		if _, err := io.ReadFull(conn, greeting[:]); err != nil {
			serverErr <- err
			return
		}
		if greeting != [3]byte{0x05, 0x01, 0x00} {
			serverErr <- fmt.Errorf("unexpected SOCKS greeting: %v", greeting)
			return
		}
		if _, err := conn.Write([]byte{0x05, 0x00}); err != nil {
			serverErr <- err
			return
		}

		var header [5]byte
		if _, err := io.ReadFull(conn, header[:]); err != nil {
			serverErr <- err
			return
		}
		if header[0] != 0x05 || header[1] != 0x01 || header[2] != 0x00 || header[3] != 0x03 {
			serverErr <- fmt.Errorf("expected domain-name SOCKS CONNECT request, got %v", header)
			return
		}
		host := make([]byte, int(header[4]))
		if _, err := io.ReadFull(conn, host); err != nil {
			serverErr <- err
			return
		}
		if string(host) != "example.org" {
			serverErr <- fmt.Errorf("SOCKS destination = %q, want example.org", host)
			return
		}
		var port [2]byte
		if _, err := io.ReadFull(conn, port[:]); err != nil {
			serverErr <- err
			return
		}
		if binary.BigEndian.Uint16(port[:]) != 443 {
			serverErr <- fmt.Errorf("SOCKS destination port = %d, want 443", binary.BigEndian.Uint16(port[:]))
			return
		}
		_, err = conn.Write([]byte{0x05, 0x00, 0x00, 0x01, 127, 0, 0, 1, 0, 0})
		serverErr <- err
	}()

	conn, err := dialSOCKS5(context.Background(), listener.Addr().String(), "example.org", "443")
	if err != nil {
		t.Fatal(err)
	}
	_ = conn.Close()
	if err := <-serverErr; err != nil {
		t.Fatal(err)
	}
}

func TestHTTPSViaSOCKSRejectsUnexpectedResponse(t *testing.T) {
	server:=httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){
		w.WriteHeader(http.StatusServiceUnavailable)
		_,_=io.WriteString(w,"maintenance")
	}))
	defer server.Close()
	proxy:=startSOCKSFixture(t,"")
	rootPool:=server.Client().Transport.(*http.Transport).TLSClientConfig.RootCAs
	_,err:=HTTPSViaSOCKS(context.Background(),proxy,HTTPSProbe{
		URL:server.URL,ExpectedStatus:http.StatusOK,Timeout:5*time.Second,RootCAs:rootPool,
	})
	if err==nil||!strings.Contains(err.Error(),"status 503") { t.Fatalf("unexpected status accepted: %v",err) }
}

func TestHTTPSViaSOCKSDoesNotFollowRedirects(t *testing.T) {
	var destinationHits atomic.Int32
	destination:=httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){destinationHits.Add(1)}))
	defer destination.Close()
	redirect:=httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){http.Redirect(w,r,destination.URL,http.StatusFound)}))
	defer redirect.Close()
	proxy:=startSOCKSFixture(t,"")
	rootPool:=redirect.Client().Transport.(*http.Transport).TLSClientConfig.RootCAs
	_,err:=HTTPSViaSOCKS(context.Background(),proxy,HTTPSProbe{
		URL:redirect.URL,ExpectedStatus:http.StatusOK,Timeout:5*time.Second,RootCAs:rootPool,
	})
	if err==nil||!strings.Contains(err.Error(),"status 302") { t.Fatalf("redirect response accepted: %v",err) }
	if destinationHits.Load()!=0 { t.Fatal("probe followed a redirect to an unconfigured destination") }
}

func TestValidateProbeAndSOCKSAddress(t *testing.T) {
	for _,probe:=range []HTTPSProbe{
		{URL:"http://example.org",ExpectedStatus:200},
		{URL:"https://user:pass@example.org",ExpectedStatus:200},
		{URL:"https://example.org/#fragment",ExpectedStatus:200},
		{URL:"https://example.org:0",ExpectedStatus:200},
		{URL:"https://example.org",ExpectedStatus:99},
		{URL:"https://example.org",ExpectedStatus:200,ExpectedBodyContains:strings.Repeat("x",4097)},
	} {
		if _,err:=validateProbe(probe);err==nil { t.Errorf("invalid probe accepted: %+v",probe) }
	}
	for _,address:=range []string{"0.0.0.0:1080","192.0.2.1:1080","example.org:1080","127.0.0.1:0","localhost"} {
		if err:=validateSOCKSAddress(address);err==nil { t.Errorf("unsafe SOCKS address accepted: %q",address) }
	}
	for _,address:=range []string{"127.0.0.1:1080","[::1]:1080","localhost:1080"} {
		if err:=validateSOCKSAddress(address);err!=nil { t.Errorf("loopback SOCKS address %q rejected: %v",address,err) }
	}
	if got,err:=normalizeSOCKSAddress("localhost:1080");err!=nil||got!="127.0.0.1:1080" {
		t.Fatalf("localhost proxy was not pinned to loopback IPv4: %q, %v",got,err)
	}
}

func TestHTTPSViaSOCKSRejectsUntrustedTLS(t *testing.T) {
	server:=httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){_,_=io.WriteString(w,"ok")}))
	defer server.Close()
	proxy:=startSOCKSFixture(t,"")
	_,err:=HTTPSViaSOCKS(context.Background(),proxy,HTTPSProbe{
		URL:server.URL,ExpectedStatus:http.StatusOK,Timeout:5*time.Second,
		RootCAs: x509CertPoolEmpty(),
	})
	if err==nil { t.Fatal("untrusted TLS certificate was accepted") }
}

func x509CertPoolEmpty() *x509.CertPool {
	return x509.NewCertPool()
}

