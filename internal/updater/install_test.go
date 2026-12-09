package updater

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"runtime"
	"strings"
	"testing"
)

func makeCLIArchive(t *testing.T, tag, goos, goarch, binaryName string, binary []byte) []byte {
	t.Helper()
	var compressed bytes.Buffer
	gz := gzip.NewWriter(&compressed)
	tw := tar.NewWriter(gz)
	root := fmt.Sprintf("routeweaver-%s-%s-%s/", tag, goos, goarch)
	if err := tw.WriteHeader(&tar.Header{Name: root, Mode: 0o755, Typeflag: tar.TypeDir}); err != nil { t.Fatal(err) }
	header := &tar.Header{
		Name: fmt.Sprintf("routeweaver-%s-%s-%s/%s", tag, goos, goarch, binaryName),
		Mode: 0o755, Size: int64(len(binary)), Typeflag: tar.TypeReg,
	}
	if err := tw.WriteHeader(header); err != nil { t.Fatal(err) }
	if _, err := tw.Write(binary); err != nil { t.Fatal(err) }
	if err := tw.Close(); err != nil { t.Fatal(err) }
	if err := gz.Close(); err != nil { t.Fatal(err) }
	return compressed.Bytes()
}

func installTestClient(t *testing.T, tag string, archive, checksums []byte, checksumOverride string) *http.Client {
	t.Helper()
	repo := "acme/RouteWeaver"
	archiveName := fmt.Sprintf("routeweaver-%s-linux-amd64.tar.gz", tag)
	archiveURL := fmt.Sprintf("https://github.com/%s/releases/download/%s/%s", repo, tag, archiveName)
	checksumURL := fmt.Sprintf("https://github.com/%s/releases/download/%s/SHA256SUMS", repo, tag)
	sum := sha256.Sum256(archive)
	digest := hex.EncodeToString(sum[:])
	if checksumOverride != "" { digest = checksumOverride }
	checksumData := []byte(fmt.Sprintf("%s  %s\n", digest, archiveName))
	if checksums != nil { checksumData = checksums }
	assets := []Asset{
		{Name: archiveName, Size: int64(len(archive)), BrowserDownloadURL: archiveURL},
		{Name: "SHA256SUMS", Size: int64(len(checksumData)), BrowserDownloadURL: checksumURL},
	}
	release, err := json.Marshal(Release{TagName:tag,Assets:assets})
	if err != nil { t.Fatal(err) }
	return &http.Client{Transport:roundTripFunc(func(r *http.Request)(*http.Response,error){
		var body []byte
		switch r.URL.String() {
		case "https://api.github.com/repos/acme/RouteWeaver/releases/latest":
			body = release
		case archiveURL:
			body = archive
		case checksumURL:
			body = checksumData
		default:
			return nil, fmt.Errorf("unexpected request URL %s",r.URL)
		}
		return &http.Response{StatusCode:200,Status:"200 OK",Header:make(http.Header),Body:io.NopCloser(bytes.NewReader(body)),ContentLength:int64(len(body)),Request:r},nil
	})}
}

func TestChecksumForAssetRejectsMissingAndDuplicateEntries(t *testing.T) {
	valid := strings.Repeat("a", 64)
	if _, err := checksumForAsset([]byte(valid+"  other.tar.gz\\n"), "routeweaver.tar.gz"); err == nil {
		t.Fatal("expected missing asset checksum to be rejected")
	}
	duplicate := []byte(valid+"  routeweaver.tar.gz\\n"+valid+"  routeweaver.tar.gz\\n")
	if _, err := checksumForAsset(duplicate, "routeweaver.tar.gz"); err == nil {
		t.Fatal("expected duplicate asset checksums to be rejected")
	}
}

func TestExtractUnixBinaryRejectsSymlinkEntries(t *testing.T) {
	var compressed bytes.Buffer
	gz := gzip.NewWriter(&compressed)
	tw := tar.NewWriter(gz)
	if err := tw.WriteHeader(&tar.Header{Name:"routeweaver-v1.2.0-linux-amd64/routeweaver", Typeflag:tar.TypeSymlink, Linkname:"../../outside"}); err != nil { t.Fatal(err) }
	if err := tw.Close(); err != nil { t.Fatal(err) }
	if err := gz.Close(); err != nil { t.Fatal(err) }
	if _, err := extractUnixBinary(compressed.Bytes(),"v1.2.0","linux","amd64"); err == nil || !strings.Contains(err.Error(),"unsupported link") {
		t.Fatalf("expected symlink rejection, got %v",err)
	}
}

func TestReplaceExecutableRejectsSymlinkTarget(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir,"real-binary")
	if err := os.WriteFile(target,[]byte("trusted"),0o755); err != nil { t.Fatal(err) }
	link := filepath.Join(dir,"routeweaver")
	if err := os.Symlink(target,link); err != nil { t.Skipf("symlink unavailable: %v",err) }
	if err := replaceExecutable(link,[]byte("replacement")); err == nil {
		t.Fatal("expected symlink executable path to be rejected")
	}
	got,err := os.ReadFile(target); if err != nil { t.Fatal(err) }
	if string(got)!="trusted" { t.Fatalf("symlink target was modified: %q",got) }
}

func TestInstallVerifiesArchiveAndKeepsPreviousBinaryForRollback(t *testing.T) {
	if runtime.GOOS == "windows" { t.Skip("atomic executable replacement is tested on Unix") }
	const tag = "v1.2.0"
	oldBinary := []byte("old-routeweaver-binary")
	newBinary := []byte("new-routeweaver-binary")
	executable := filepath.Join(t.TempDir(),"routeweaver")
	if err:=os.WriteFile(executable,oldBinary,0o755); err!=nil { t.Fatal(err) }
	archive:=makeCLIArchive(t,tag,"linux","amd64","routeweaver",newBinary)
	client:=installTestClient(t,tag,archive,nil,"")
	if err:=Install(context.Background(),"acme/RouteWeaver","1.1.0",executable,"linux","amd64",client); err!=nil { t.Fatalf("Install failed: %v",err) }
	got,err:=os.ReadFile(executable); if err!=nil { t.Fatal(err) }
	if !bytes.Equal(got,newBinary) { t.Fatalf("installed binary = %q, want %q",got,newBinary) }
	backup,err:=os.ReadFile(executable+".previous"); if err!=nil { t.Fatalf("previous binary backup missing: %v",err) }
	if !bytes.Equal(backup,oldBinary) { t.Fatalf("backup = %q, want %q",backup,oldBinary) }
	if err:=Rollback(executable); err!=nil { t.Fatalf("Rollback failed: %v",err) }
	restored,err:=os.ReadFile(executable); if err!=nil { t.Fatal(err) }
	if !bytes.Equal(restored,oldBinary) { t.Fatalf("rollback binary = %q, want %q",restored,oldBinary) }
	if _,err:=os.Lstat(executable+".previous"); !os.IsNotExist(err) { t.Fatalf("rollback should consume backup, got %v",err) }
}

func TestInstallChecksumMismatchLeavesExecutableUntouched(t *testing.T) {
	oldBinary:=[]byte("trusted-current-binary")
	executable:=filepath.Join(t.TempDir(),"routeweaver")
	if err:=os.WriteFile(executable,oldBinary,0o755); err!=nil { t.Fatal(err) }
	archive:=makeCLIArchive(t,"v1.2.0","linux","amd64","routeweaver",[]byte("untrusted-new-binary"))
	client:=installTestClient(t,"v1.2.0",archive,nil,strings.Repeat("0",64))
	err:=Install(context.Background(),"acme/RouteWeaver","1.1.0",executable,"linux","amd64",client)
	if err==nil || !strings.Contains(err.Error(),"checksum") { t.Fatalf("expected checksum error, got %v",err) }
	got,readErr:=os.ReadFile(executable); if readErr!=nil { t.Fatal(readErr) }
	if !bytes.Equal(got,oldBinary) { t.Fatalf("executable changed after checksum failure: %q",got) }
	if _,statErr:=os.Lstat(executable+".previous"); !os.IsNotExist(statErr) { t.Fatalf("backup must not be created before verification: %v",statErr) }
}

func TestInstallRejectsExistingBackupInsteadOfOverwritingIt(t *testing.T) {
	dir:=t.TempDir(); executable:=filepath.Join(dir,"routeweaver")
	if err:=os.WriteFile(executable,[]byte("current"),0o755); err!=nil { t.Fatal(err) }
	if err:=os.WriteFile(executable+".previous",[]byte("older-backup"),0o600); err!=nil { t.Fatal(err) }
	archive:=makeCLIArchive(t,"v1.2.0","linux","amd64","routeweaver",[]byte("new"))
	err:=Install(context.Background(),"acme/RouteWeaver","1.1.0",executable,"linux","amd64",installTestClient(t,"v1.2.0",archive,nil,""))
	if err==nil || !strings.Contains(err.Error(),"backup") { t.Fatalf("expected existing backup refusal, got %v",err) }
	got,_:=os.ReadFile(executable+".previous")
	if string(got)!="older-backup" { t.Fatalf("existing backup was overwritten: %q",got) }
}

func TestInstallWindowsRequiresWindowsRuntime(t *testing.T) {
	if runtime.GOOS == "windows" { t.Skip("Windows installer is exercised by Windows-specific helper integration tests") }
	executable:=filepath.Join(t.TempDir(),"routeweaver.exe")
	oldBinary:=[]byte("windows-binary")
	if err:=os.WriteFile(executable,oldBinary,0o755); err!=nil { t.Fatal(err) }
	err:=Install(context.Background(),"acme/RouteWeaver","1.1.0",executable,"windows","amd64",nil)
	if err==nil || !strings.Contains(err.Error(),"Windows build") { t.Fatalf("expected Windows runtime guard, got %v",err) }
	got,_:=os.ReadFile(executable)
	if !bytes.Equal(got,oldBinary) { t.Fatalf("Windows unsupported path modified executable: %q",got) }
}

func TestInstallRejectsArchivePathTraversal(t *testing.T) {
	var compressed bytes.Buffer
	gz:=gzip.NewWriter(&compressed); tw:=tar.NewWriter(gz)
	payload:=[]byte("malicious")
	if err:=tw.WriteHeader(&tar.Header{Name:"../routeweaver",Mode:0o755,Size:int64(len(payload)),Typeflag:tar.TypeReg}); err!=nil { t.Fatal(err) }
	if _,err:=tw.Write(payload); err!=nil { t.Fatal(err) }
	if err:=tw.Close(); err!=nil { t.Fatal(err) }; if err:=gz.Close(); err!=nil { t.Fatal(err) }
	executable:=filepath.Join(t.TempDir(),"routeweaver")
	if err:=os.WriteFile(executable,[]byte("current"),0o755); err!=nil { t.Fatal(err) }
	err:=Install(context.Background(),"acme/RouteWeaver","1.1.0",executable,"linux","amd64",installTestClient(t,"v1.2.0",compressed.Bytes(),nil,""))
	if err==nil { t.Fatal("expected archive traversal rejection") }
	if _,err:=os.Lstat(filepath.Join(filepath.Dir(executable),"routeweaver")); err!=nil { t.Fatalf("current executable disappeared: %v",err) }
}


func makeWindowsCLIArchive(t *testing.T, tag, goarch, binaryName string, binary []byte) []byte {
	t.Helper()
	var compressed bytes.Buffer
	zw := zip.NewWriter(&compressed)
	root := fmt.Sprintf("routeweaver-%s-windows-%s/", tag, goarch)
	if _, err := zw.Create(root); err != nil { t.Fatal(err) }
	file, err := zw.Create(root + binaryName)
	if err != nil { t.Fatal(err) }
	if _, err := file.Write(binary); err != nil { t.Fatal(err) }
	if err := zw.Close(); err != nil { t.Fatal(err) }
	return compressed.Bytes()
}

// Windows ZIP extraction regression tests.
func TestExtractWindowsBinaryAcceptsExpectedExecutableOnly(t *testing.T) {
	archive := makeWindowsCLIArchive(t, "v1.2.0", "amd64", "routeweaver.exe", []byte("windows-binary"))
	got, err := extractWindowsBinary(archive, "v1.2.0", "amd64")
	if err != nil { t.Fatalf("extractWindowsBinary failed: %v", err) }
	if string(got) != "windows-binary" { t.Fatalf("binary = %q", got) }
}

func TestExtractWindowsBinaryRejectsTraversalAndDuplicateExecutable(t *testing.T) {
	for name, entries := range map[string][]struct{name string; data []byte}{
		"traversal": {{name:"../routeweaver.exe",data:[]byte("bad")}},
		"duplicate": {{name:"routeweaver-v1.2.0-windows-amd64/routeweaver.exe",data:[]byte("one")},{name:"routeweaver-v1.2.0-windows-amd64/routeweaver.exe",data:[]byte("two")}},
	} {
		t.Run(name,func(t *testing.T){
			var compressed bytes.Buffer
			zw:=zip.NewWriter(&compressed)
			for _,entry:=range entries {
				f,err:=zw.Create(entry.name); if err!=nil { t.Fatal(err) }
				if _,err:=f.Write(entry.data); err!=nil { t.Fatal(err) }
			}
			if err:=zw.Close(); err!=nil { t.Fatal(err) }
			if _,err:=extractWindowsBinary(compressed.Bytes(),"v1.2.0","amd64"); err==nil {
				t.Fatal("expected unsafe archive to be rejected")
			}
		})
	}
}

func TestExtractWindowsBinaryRejectsWindowsSpecificUnsafePaths(t *testing.T) {
	for _, name := range []string{"C:/routeweaver.exe", "folder\\\\routeweaver.exe", "/routeweaver.exe"} {
		t.Run(name, func(t *testing.T) {
			var compressed bytes.Buffer
			zw := zip.NewWriter(&compressed)
			file, err := zw.Create(name)
			if err != nil { t.Fatal(err) }
			if _, err := file.Write([]byte("bad")); err != nil { t.Fatal(err) }
			if err := zw.Close(); err != nil { t.Fatal(err) }
			if _, err := extractWindowsBinary(compressed.Bytes(), "v1.2.0", "amd64"); err == nil {
				t.Fatalf("expected unsafe path %q to be rejected", name)
			}
		})
	}
}
