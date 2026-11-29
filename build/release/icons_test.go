package main

import (
	"bytes"
	"encoding/binary"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

var pngSig = []byte("\x89PNG\r\n\x1a\n")

func fakePNGs(sizes ...int) map[int][]byte {
	m := map[int][]byte{}
	for _, s := range sizes {
		m[s] = append(append([]byte{}, pngSig...), bytes.Repeat([]byte{byte(s)}, s)...)
	}
	return m
}

func TestICOHeaderListsEverySize(t *testing.T) {
	sizes := []int{16, 32, 48, 64, 128, 256}
	var buf bytes.Buffer
	if err := writeICO(&buf, fakePNGs(sizes...)); err != nil {
		t.Fatal(err)
	}
	b := buf.Bytes()
	if r, typ, n := binary.LittleEndian.Uint16(b), binary.LittleEndian.Uint16(b[2:]), binary.LittleEndian.Uint16(b[4:]); r != 0 || typ != 1 || n != 6 {
		t.Fatalf("header = %d %d %d, want 0 1 6", r, typ, n)
	}
	for i, s := range sizes {
		e := b[6+16*i:]
		want := byte(s)
		if s == 256 {
			want = 0
		}
		if e[0] != want || e[1] != want {
			t.Errorf("entry %d: width/height bytes %d/%d, want %d", i, e[0], e[1], want)
		}
		size := binary.LittleEndian.Uint32(e[8:])
		off := binary.LittleEndian.Uint32(e[12:])
		if int(size) != len(pngSig)+s {
			t.Errorf("entry %d: size %d", i, size)
		}
		if !bytes.HasPrefix(b[off:], pngSig) {
			t.Errorf("entry %d: offset %d does not point at a PNG signature", i, off)
		}
	}
}

func TestICNSLengthsAddUp(t *testing.T) {
	sizes := []int{16, 32, 64, 128, 256, 512, 1024}
	var buf bytes.Buffer
	if err := writeICNS(&buf, fakePNGs(sizes...)); err != nil {
		t.Fatal(err)
	}
	b := buf.Bytes()
	if string(b[:4]) != "icns" || int(binary.BigEndian.Uint32(b[4:])) != len(b) {
		t.Fatalf("bad header or total length (%d)", len(b))
	}
	types := []string{"icp4", "icp5", "icp6", "ic07", "ic08", "ic09", "ic10"}
	pos := 8
	for i, typ := range types {
		if string(b[pos:pos+4]) != typ {
			t.Fatalf("block %d: type %q, want %q", i, b[pos:pos+4], typ)
		}
		n := int(binary.BigEndian.Uint32(b[pos+4:]))
		if n != 8+len(pngSig)+sizes[i] || !bytes.HasPrefix(b[pos+8:], pngSig) {
			t.Fatalf("block %s: length %d or payload wrong", typ, n)
		}
		pos += n
	}
	if pos != len(b) {
		t.Fatalf("blocks end at %d, file is %d", pos, len(b))
	}
}

// realPNGs loads the checked-in rasters, so the reference tools get real images.
func realPNGs(t *testing.T) map[int][]byte {
	t.Helper()
	m := map[int][]byte{}
	for _, s := range []int{16, 32, 48, 64, 128, 256, 512, 1024} {
		b, err := os.ReadFile(filepath.Join("..", "desktop", "turbine", "app-"+strconv.Itoa(s)+".png"))
		if err != nil {
			t.Fatal("checked-in raster missing: ", err)
		}
		m[s] = b
	}
	return m
}

func TestICNSAgainstIconutil(t *testing.T) {
	if testing.Short() {
		t.Skip("runs iconutil")
	}
	bin, err := exec.LookPath("iconutil")
	if err != nil {
		t.Skip("iconutil not available")
	}
	var buf bytes.Buffer
	if err := writeICNS(&buf, realPNGs(t)); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	f := filepath.Join(dir, "app.icns")
	if err := os.WriteFile(f, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(bin, "-c", "iconset", f).CombinedOutput(); err != nil {
		t.Fatalf("iconutil: %v\n%s", err, out)
	}
	ents, err := os.ReadDir(filepath.Join(dir, "app.iconset"))
	if err != nil {
		t.Fatal(err)
	}
	if len(ents) != 7 {
		t.Errorf("iconset has %d files, want 7", len(ents))
	}
}

func TestICOAgainstSips(t *testing.T) {
	if testing.Short() {
		t.Skip("runs sips")
	}
	bin, err := exec.LookPath("sips")
	if err != nil {
		t.Skip("sips not available")
	}
	var buf bytes.Buffer
	if err := writeICO(&buf, realPNGs(t)); err != nil {
		t.Fatal(err)
	}
	f := filepath.Join(t.TempDir(), "app.ico")
	if err := os.WriteFile(f, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(bin, "-g", "pixelWidth", f).CombinedOutput()
	if err != nil {
		t.Fatalf("sips: %v\n%s", err, out)
	}
	// sips reads the largest image: 256 px.
	_, width, found := strings.Cut(string(out), "pixelWidth:")
	if n, err := strconv.Atoi(strings.TrimSpace(width)); !found || err != nil || n != 256 {
		t.Errorf("sips pixelWidth: %s", out)
	}
}
