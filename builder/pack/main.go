// Command pack turns the cross-compiled provider binaries into the release
// layout the Terraform Registry expects:
//
//	<name>_<version>_<os>_<arch>.zip   (one per binary, binary mode 0755)
//	<name>_<version>_manifest.json     (copy of terraform-registry-manifest.json)
//	<name>_<version>_SHA256SUMS        (lowercase hex, "hash  file", LF endings)
//
// It is used by builder/release.sh and builder/release.ps1 so that both
// platforms produce byte-identical packaging (Windows zip tools do not record
// Unix permissions, which breaks the binary on Linux/macOS).
//
// Usage: go run ./builder/pack -name terraform-provider-ardoq -version 1.2.3 -bin dist/bin -out dist
package main

import (
	"archive/zip"
	"crypto/sha256"
	"encoding/hex"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

func main() {
	name := flag.String("name", "", "provider name, e.g. terraform-provider-ardoq")
	version := flag.String("version", "", "release version without leading v")
	binDir := flag.String("bin", "", "directory with <os>_<arch>/<binary> subdirectories")
	outDir := flag.String("out", "", "output directory for release assets")
	manifest := flag.String("manifest", "terraform-registry-manifest.json", "registry manifest to ship")
	flag.Parse()

	if *name == "" || *version == "" || *binDir == "" || *outDir == "" {
		flag.Usage()
		os.Exit(2)
	}

	platforms, err := os.ReadDir(*binDir)
	if err != nil {
		log.Fatalf("read %s: %v", *binDir, err)
	}

	var assets []string
	for _, p := range platforms {
		if !p.IsDir() {
			continue
		}
		platDir := filepath.Join(*binDir, p.Name())
		files, err := os.ReadDir(platDir)
		if err != nil {
			log.Fatal(err)
		}
		if len(files) != 1 {
			log.Fatalf("%s: expected exactly one binary, found %d", platDir, len(files))
		}
		zipName := fmt.Sprintf("%s_%s_%s.zip", *name, *version, p.Name())
		if err := writeZip(filepath.Join(*outDir, zipName), filepath.Join(platDir, files[0].Name())); err != nil {
			log.Fatalf("zip %s: %v", zipName, err)
		}
		assets = append(assets, zipName)
	}
	if len(assets) == 0 {
		log.Fatalf("no binaries found under %s", *binDir)
	}

	manifestName := fmt.Sprintf("%s_%s_manifest.json", *name, *version)
	if err := copyFile(*manifest, filepath.Join(*outDir, manifestName)); err != nil {
		log.Fatalf("copy manifest: %v", err)
	}
	assets = append(assets, manifestName)

	sort.Strings(assets)
	var sums strings.Builder
	for _, a := range assets {
		h, err := sha256File(filepath.Join(*outDir, a))
		if err != nil {
			log.Fatal(err)
		}
		fmt.Fprintf(&sums, "%s  %s\n", h, a)
	}
	sumsName := fmt.Sprintf("%s_%s_SHA256SUMS", *name, *version)
	if err := os.WriteFile(filepath.Join(*outDir, sumsName), []byte(sums.String()), 0o644); err != nil {
		log.Fatal(err)
	}

	for _, a := range append(assets, sumsName) {
		fmt.Println(filepath.Join(*outDir, a))
	}
}

func writeZip(dst, binary string) error {
	src, err := os.Open(binary)
	if err != nil {
		return err
	}
	defer src.Close()
	st, err := src.Stat()
	if err != nil {
		return err
	}

	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	defer out.Close()

	zw := zip.NewWriter(out)
	hdr, err := zip.FileInfoHeader(st)
	if err != nil {
		return err
	}
	hdr.Name = filepath.Base(binary)
	hdr.Method = zip.Deflate
	hdr.SetMode(0o755)
	w, err := zw.CreateHeader(hdr)
	if err != nil {
		return err
	}
	if _, err := io.Copy(w, src); err != nil {
		return err
	}
	return zw.Close()
}

func copyFile(src, dst string) error {
	b, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	return os.WriteFile(dst, b, 0o644)
}

func sha256File(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
