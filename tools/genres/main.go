// Command genres writes the Windows resource objects (app icon + manifest)
// that `go build` links into LiberationDPI.exe automatically:
//
//	rsrc_windows_amd64.syso
//	rsrc_windows_arm64.syso
//
// It uses only the standard library, so it works offline. Re-run it after
// changing the icon or manifest:
//
//	go run ./tools/genres
package main

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"os"
	"sort"

	"github.com/usamagulzar/liberationdpi/internal/icon"
)

const manifest = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<assembly xmlns="urn:schemas-microsoft-com:asm.v1" manifestVersion="1.0">
  <assemblyIdentity type="win32" name="LiberationDPI" version="1.0.0.0"/>
  <description>LiberationDPI</description>
  <trustInfo xmlns="urn:schemas-microsoft-com:asm.v3">
    <security><requestedPrivileges>
      <!-- The app elevates itself (and keeps working without admin rights). -->
      <requestedExecutionLevel level="asInvoker" uiAccess="false"/>
    </requestedPrivileges></security>
  </trustInfo>
  <compatibility xmlns="urn:schemas-microsoft-com:compatibility.v1"><application>
    <supportedOS Id="{8e0f7a12-bfb3-4fe8-b9a5-48fd50a15a9a}"/>
    <supportedOS Id="{1f676c76-80e1-4239-95bb-83d0f6d0da78}"/>
  </application></compatibility>
  <dependency><dependentAssembly>
    <assemblyIdentity type="win32" name="Microsoft.Windows.Common-Controls" version="6.0.0.0" processorArchitecture="*" publicKeyToken="6595b64144ccf1df" language="*"/>
  </dependentAssembly></dependency>
  <application xmlns="urn:schemas-microsoft-com:asm.v3"><windowsSettings>
    <dpiAware xmlns="http://schemas.microsoft.com/SMI/2005/WindowsSettings">true/pm</dpiAware>
    <dpiAwareness xmlns="http://schemas.microsoft.com/SMI/2016/WindowsSettings">PerMonitorV2,PerMonitor</dpiAwareness>
    <longPathAware xmlns="http://schemas.microsoft.com/SMI/2016/WindowsSettings">true</longPathAware>
  </windowsSettings></application>
</assembly>
`

// Resource types.
const (
	rtIcon      = 3
	rtGroupIcon = 14
	rtManifest  = 24
)

const langNeutral = 0

// node is a resource-tree node: directories have children, leaves have data.
type node struct {
	id       uint32
	children []*node
	data     []byte
	leaf     bool
}

func dir(id uint32, kids ...*node) *node { return &node{id: id, children: kids} }
func leaf(id uint32, b []byte) *node     { return &node{id: id, data: b, leaf: true} }

func buildTree() *node {
	sizes := []int{16, 24, 32, 48, 64, 256}
	var iconNodes []*node
	var group bytes.Buffer
	binary.Write(&group, binary.LittleEndian, [3]uint16{0, 1, uint16(len(sizes))}) // reserved, type=icon, count
	for i, sz := range sizes {
		id := uint32(i + 1)
		var data []byte
		if sz == 256 {
			data = icon.PNG(256, icon.Brand) // PNG-compressed, as Windows expects for 256 px
		} else {
			data = icon.IconResource(sz, icon.Brand)
		}
		iconNodes = append(iconNodes, dir(id, leaf(langNeutral, data)))
		w := byte(sz)
		if sz >= 256 {
			w = 0
		}
		group.Write([]byte{w, w, 0, 0})
		binary.Write(&group, binary.LittleEndian, struct {
			Planes, Bits uint16
			Bytes        uint32
			ID           uint16
		}{1, 32, uint32(len(data)), uint16(id)})
	}
	root := dir(0,
		dir(rtIcon, iconNodes...),
		dir(rtGroupIcon, dir(1, leaf(langNeutral, group.Bytes()))),
		dir(rtManifest, dir(1, leaf(langNeutral, []byte(manifest)))),
	)
	var sortRec func(n *node)
	sortRec = func(n *node) {
		sort.Slice(n.children, func(i, j int) bool { return n.children[i].id < n.children[j].id })
		for _, c := range n.children {
			sortRec(c)
		}
	}
	sortRec(root)
	return root
}

// encode lays out the resource section and returns its bytes plus the offsets
// of every data entry's RVA field (each needs an image-relative relocation).
func encode(root *node) (sec []byte, relocs []uint32) {
	// 1. Directories in breadth-first order get consecutive offsets.
	var dirs, leaves []*node
	queue := []*node{root}
	for len(queue) > 0 {
		n := queue[0]
		queue = queue[1:]
		dirs = append(dirs, n)
		for _, c := range n.children {
			if c.leaf {
				leaves = append(leaves, c)
			} else {
				queue = append(queue, c)
			}
		}
	}
	dirOff := map[*node]uint32{}
	off := uint32(0)
	for _, d := range dirs {
		dirOff[d] = off
		off += 16 + 8*uint32(len(d.children))
	}
	entOff := map[*node]uint32{}
	for _, l := range leaves {
		entOff[l] = off
		off += 16
	}
	dataOff := map[*node]uint32{}
	for _, l := range leaves {
		dataOff[l] = off
		off += (uint32(len(l.data)) + 3) &^ 3
	}

	// 2. Write directories, data entries, then raw data.
	var b bytes.Buffer
	w := func(v any) { binary.Write(&b, binary.LittleEndian, v) }
	for _, d := range dirs {
		w(struct {
			Characteristics, TimeDateStamp uint32
			Major, Minor                   uint16
			Named, IDs                     uint16
		}{0, 0, 0, 0, 0, uint16(len(d.children))})
		for _, c := range d.children {
			w(c.id)
			if c.leaf {
				w(entOff[c])
			} else {
				w(dirOff[c] | 0x80000000)
			}
		}
	}
	for _, l := range leaves {
		relocs = append(relocs, uint32(b.Len()))
		w(struct{ RVA, Size, CodePage, Reserved uint32 }{dataOff[l], uint32(len(l.data)), 0, 0})
	}
	for _, l := range leaves {
		b.Write(l.data)
		for b.Len()%4 != 0 {
			b.WriteByte(0)
		}
	}
	return b.Bytes(), relocs
}

// coff wraps the section in a COFF object with ADDR32NB relocations.
func coff(machine, relType uint16, sec []byte, relocs []uint32) []byte {
	const hdrSize, secHdrSize = 20, 40
	rawOff := uint32(hdrSize + secHdrSize)
	relOff := rawOff + uint32(len(sec))
	symOff := relOff + uint32(len(relocs))*10

	var b bytes.Buffer
	w := func(v any) { binary.Write(&b, binary.LittleEndian, v) }
	w(struct {
		Machine, Sections          uint16
		Time, SymPtr, SymCount     uint32
		OptHeaderSize, Characteris uint16
	}{machine, 1, 0, symOff, 2, 0, 0}) // two symbol-table records: the section symbol + its aux record
	name := [8]byte{'.', 'r', 's', 'r', 'c'}
	w(struct {
		Name                          [8]byte
		VSize, VAddr, RawSize, RawPtr uint32
		RelPtr, LinePtr               uint32
		NRel, NLine                   uint16
		Flags                         uint32
	}{name, 0, 0, uint32(len(sec)), rawOff, relOff, 0, uint16(len(relocs)), 0, 0x40000040})
	b.Write(sec)
	for _, r := range relocs {
		w(struct {
			Addr, Sym uint32
			Type      uint16
		}{r, 0, relType})
	}
	// section symbol .rsrc + aux record
	w(struct {
		Name        [8]byte
		Value       uint32
		Section     int16
		Type        uint16
		Class, NAux uint8
	}{name, 0, 1, 0, 3, 1})
	w(struct {
		Length        uint32
		NReloc, NLine uint16
		Checksum      uint32
		Number        uint16
		Selection     uint8
		Unused        [3]uint8
	}{Length: uint32(len(sec)), NReloc: uint16(len(relocs))})
	w(uint32(4)) // empty string table
	return b.Bytes()
}

func main() {
	sec, relocs := encode(buildTree())
	targets := []struct {
		file    string
		machine uint16
		rel     uint16
	}{
		{"rsrc_windows_amd64.syso", 0x8664, 3}, // IMAGE_FILE_MACHINE_AMD64, IMAGE_REL_AMD64_ADDR32NB
		{"rsrc_windows_arm64.syso", 0xAA64, 2}, // IMAGE_FILE_MACHINE_ARM64, IMAGE_REL_ARM64_ADDR32NB
	}
	for _, t := range targets {
		if err := os.WriteFile(t.file, coff(t.machine, t.rel, sec, relocs), 0o644); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		fmt.Printf("wrote %s (%d bytes of resources, %d entries)\n", t.file, len(sec), len(relocs))
	}
}
