package updater

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
)

type roundTripFunc func(*http.Request) (*http.Response, error)
func (fn roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return fn(r) }

func releaseJSON(tag string, draft, prerelease bool, repo string) []byte {
	ext := "tar.gz"
	if strings.Contains(tag, "windows") { ext = "zip" }
	_ = ext
	assets := []Asset{
		{Name: fmt.Sprintf("routeweaver-%s-linux-amd64.tar.gz", tag), Size: 100, BrowserDownloadURL: fmt.Sprintf("https://github.com/%s/releases/download/%s/routeweaver-%s-linux-amd64.tar.gz", repo, tag, tag)},
		{Name: "SHA256SUMS", Size: 80, BrowserDownloadURL: fmt.Sprintf("https://github.com/%s/releases/download/%s/SHA256SUMS", repo, tag)},
	}
	data, _ := json.Marshal(Release{TagName:tag,Draft:draft,Prerelease:prerelease,Assets:assets})
	return data
}

func clientFor(body []byte) *http.Client {
	return &http.Client{Transport:roundTripFunc(func(r *http.Request)(*http.Response,error){
		if r.URL.String() != "https://api.github.com/repos/acme/RouteWeaver/releases/latest" { return nil, fmt.Errorf("unexpected URL: %s",r.URL) }
		return &http.Response{StatusCode:200,Status:"200 OK",Header:make(http.Header),Body:io.NopCloser(strings.NewReader(string(body))),ContentLength:int64(len(body)),Request:r},nil
	})}
}

func TestHTTPClientRedirectPolicyAllowsGitHubAssetsAndBlocksUnknownHosts(t *testing.T) {
	client := newHTTPClient()
	for _, host := range []string{"api.github.com","github.com","release-assets.githubusercontent.com","objects.githubusercontent.com","github-releases.githubusercontent.com"} {
		request, err := http.NewRequest(http.MethodGet,"https://"+host+"/asset",nil)
		if err != nil { t.Fatal(err) }
		if err := client.CheckRedirect(request, []*http.Request{{URL: request.URL}}); err != nil {
			t.Errorf("trusted host %s was rejected: %v",host,err)
		}
	}
	request, err := http.NewRequest(http.MethodGet,"https://evil.example/asset",nil)
	if err != nil { t.Fatal(err) }
	if err := client.CheckRedirect(request, []*http.Request{{URL: request.URL}}); err == nil {
		t.Fatal("untrusted redirect host was accepted")
	}
}

func TestParseVersionSupportsBuildMetadataAndRejectsInvalidIdentifiers(t *testing.T) {
	if _, err := parseVersion("v1.2.3+build.42"); err != nil {
		t.Fatalf("valid SemVer build metadata was rejected: %v",err)
	}
	for _, invalid := range []string{"1.2.3-alpha..1","1.2.3-01","1.2.3+meta..x"} {
		if _, err := parseVersion(invalid); err == nil {
			t.Errorf("invalid SemVer %q was accepted",invalid)
		}
	}
}

func TestCheckReportsNewerPlatformReleaseAndChecksumAsset(t *testing.T) {
	body:=releaseJSON("v1.2.0",false,false,"acme/RouteWeaver")
	result,err:=check(context.Background(),"acme/RouteWeaver","1.1.0","linux","amd64",clientFor(body))
	if err!=nil { t.Fatal(err) }
	if !result.UpdateAvailable || result.LatestVersion!="v1.2.0" { t.Fatalf("unexpected result: %+v",result) }
	if result.AssetName!="routeweaver-v1.2.0-linux-amd64.tar.gz" || result.ChecksumsName!="SHA256SUMS" { t.Fatalf("unexpected assets: %+v",result) }
}

func TestCheckTreatsStableReleaseAsNewerThanDevelopmentBuild(t *testing.T) {
	body:=releaseJSON("v0.6.0",false,false,"acme/RouteWeaver")
	result,err:=check(context.Background(),"acme/RouteWeaver","0.6.0-dev","linux","amd64",clientFor(body))
	if err!=nil { t.Fatal(err) }
	if !result.UpdateAvailable { t.Fatalf("stable release must be newer than dev build: %+v",result) }
}

func TestCheckReportsCurrentWhenLatestIsNotNewer(t *testing.T) {
	body:=releaseJSON("v1.0.0",false,false,"acme/RouteWeaver")
	result,err:=check(context.Background(),"acme/RouteWeaver","1.0.0","linux","amd64",clientFor(body))
	if err!=nil { t.Fatal(err) }
	if result.UpdateAvailable { t.Fatalf("unexpected update: %+v",result) }
}

func TestCheckRejectsUnsupportedPlatformAsset(t *testing.T) {
	body:=releaseJSON("v1.2.0",false,false,"acme/RouteWeaver")
	_,err:=check(context.Background(),"acme/RouteWeaver","1.0.0","freebsd","riscv64",clientFor(body))
	if err==nil || !strings.Contains(err.Error(),"no release archive") { t.Fatalf("expected unsupported platform error, got %v",err) }
}

func TestCheckRejectsInvalidTagAndUnsafeAssetURL(t *testing.T) {
	for _,tc:=range []struct{name,tag,url string}{
		{"invalid tag","latest","https://github.com/acme/RouteWeaver/releases/download/latest/routeweaver-latest-linux-amd64.tar.gz"},
		{"untrusted asset URL","v1.2.0","https://evil.example/routeweaver-v1.2.0-linux-amd64.tar.gz"},
	} {
		t.Run(tc.name,func(t *testing.T){
			body:=releaseJSON(tc.tag,false,false,"acme/RouteWeaver")
			var rel Release
			if err:=json.Unmarshal(body,&rel); err!=nil { t.Fatal(err) }
			rel.Assets[0].BrowserDownloadURL=tc.url
			body,_=json.Marshal(rel)
			_,err:=check(context.Background(),"acme/RouteWeaver","1.0.0","linux","amd64",clientFor(body))
			if err==nil { t.Fatal("expected validation error") }
		})
	}
}

func TestCheckRejectsMalformedRepositoryAndCurrentVersion(t *testing.T) {
	body:=releaseJSON("v1.2.0",false,false,"acme/RouteWeaver")
	if _,err:=check(context.Background(),"../RouteWeaver","1.0.0","linux","amd64",clientFor(body)); err==nil { t.Fatal("expected invalid repository error") }
	if _,err:=check(context.Background(),"acme/RouteWeaver","dev","linux","amd64",clientFor(body)); err==nil { t.Fatal("expected invalid current version error") }
}
