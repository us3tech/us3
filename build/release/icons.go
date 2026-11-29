package main

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
)

var icoSizes = []int{16, 32, 48, 64, 128, 256}

// icnsTypes maps a PNG size to its icns block type; ic10 is 512@2x and
// takes the 1024 px image.
var icnsTypes = []struct {
	typ  string
	size int
}{
	{"icp4", 16}, {"icp5", 32}, {"icp6", 64}, {"ic07", 128},
	{"ic08", 256}, {"ic09", 512}, {"ic10", 1024},
}

// writeICO writes PNG-compressed entries (Windows Vista and later).
// A width or height of 256 is stored as 0.
func writeICO(w io.Writer, pngs map[int][]byte) error {
	var head, body bytes.Buffer
	head.Write([]byte{0, 0, 1, 0})
	binary.Write(&head, binary.LittleEndian, uint16(len(icoSizes)))
	off := 6 + 16*len(icoSizes)
	for _, s := range icoSizes {
		p, ok := pngs[s]
		if !ok {
			return fmt.Errorf("ico: no %d px image", s)
		}
		dim := byte(s)
		if s == 256 {
			dim = 0
		}
		head.Write([]byte{dim, dim, 0, 0})
		binary.Write(&head, binary.LittleEndian, uint16(1))  // planes
		binary.Write(&head, binary.LittleEndian, uint16(32)) // bit depth
		binary.Write(&head, binary.LittleEndian, uint32(len(p)))
		binary.Write(&head, binary.LittleEndian, uint32(off+body.Len()))
		body.Write(p)
	}
	if _, err := w.Write(head.Bytes()); err != nil {
		return err
	}
	_, err := w.Write(body.Bytes())
	return err
}

func writeICNS(w io.Writer, pngs map[int][]byte) error {
	var body bytes.Buffer
	for _, e := range icnsTypes {
		p, ok := pngs[e.size]
		if !ok {
			return fmt.Errorf("icns: no %d px image", e.size)
		}
		body.WriteString(e.typ)
		binary.Write(&body, binary.BigEndian, uint32(8+len(p)))
		body.Write(p)
	}
	var head bytes.Buffer
	head.WriteString("icns")
	binary.Write(&head, binary.BigEndian, uint32(8+body.Len()))
	if _, err := w.Write(head.Bytes()); err != nil {
		return err
	}
	_, err := w.Write(body.Bytes())
	return err
}

var pngName = regexp.MustCompile(`^app-(\d+)\.png$`)

// writeIcons turns build/desktop/<tool>/app-N.png into app.ico and app.icns
// beside them (docs/release-design.md §4).
func writeIcons(root string) error {
	dirs, err := filepath.Glob(filepath.Join(root, "build", "desktop", "*"))
	if err != nil {
		return err
	}
	for _, dir := range dirs {
		files, _ := filepath.Glob(filepath.Join(dir, "app-*.png"))
		pngs := map[int][]byte{}
		for _, f := range files {
			m := pngName.FindStringSubmatch(filepath.Base(f))
			if m == nil {
				continue
			}
			n, _ := strconv.Atoi(m[1])
			if pngs[n], err = os.ReadFile(f); err != nil {
				return err
			}
		}
		if len(pngs) == 0 {
			continue
		}
		for name, write := range map[string]func(io.Writer, map[int][]byte) error{"app.ico": writeICO, "app.icns": writeICNS} {
			var buf bytes.Buffer
			if err := write(&buf, pngs); err != nil {
				return fmt.Errorf("%s: %w", dir, err)
			}
			if err := os.WriteFile(filepath.Join(dir, name), buf.Bytes(), 0o644); err != nil {
				return err
			}
		}
	}
	return nil
}
