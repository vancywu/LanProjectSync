package main

import (
	"bytes"
	"encoding/binary"
	"flag"
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"
	"unicode/utf16"
)

const (
	rtIcon      uint16 = 3
	rtGroupIcon uint16 = 14
	rtVersion   uint16 = 16
	rtManifest  uint16 = 24
	langENUS    uint16 = 0x0409

	imageFileMachineAMD64   uint16 = 0x8664
	imageScnCntInitData     uint32 = 0x00000040
	imageScnMemRead         uint32 = 0x40000000
	imageRelAMD64Addr32NB   uint16 = 0x0003
	imageSymClassStatic     uint8  = 3
	vsFixedFileInfoSig      uint32 = 0xFEEF04BD
	vsFixedFileInfoStruct   uint32 = 0x00010000
	vosNTWindows32          uint32 = 0x00040004
	vftApp                  uint32 = 0x00000001
	dirFlag                 uint32 = 0x80000000
	defaultCompany          string = "Vancy"
	defaultDescription      string = "GeneralStore"
	defaultProductName      string = "GeneralStore"
	defaultOriginalFilename string = "GeneralStore.exe"
	resourceLangCodePage    string = "040904B0"
)

type resourceEntry struct {
	typeID uint16
	resID  uint16
	data   []byte
}

func main() {
	icoPath := flag.String("ico", "", "Path to .ico file")
	manifestPath := flag.String("manifest", "", "Path to Windows .manifest file")
	versionFile := flag.String("version-file", "", "Path to VERSION file")
	versionStr := flag.String("version", "", "Version string (overrides version-file)")
	outPath := flag.String("out", "rsrc_windows_amd64.syso", "Output COFF .syso file path")
	flag.Parse()

	ver := strings.TrimSpace(*versionStr)
	if ver == "" && *versionFile != "" {
		parsed, err := readVersionFromFile(*versionFile)
		if err != nil {
			fatal(err)
		}
		ver = parsed
	}
	if ver == "" {
		ver = "0.0.0"
	}

	var entries []resourceEntry
	if *icoPath != "" {
		icoBytes, err := os.ReadFile(*icoPath)
		if err != nil {
			fatal(fmt.Errorf("read icon: %w", err))
		}
		iconEntries, err := buildIconResources(icoBytes)
		if err != nil {
			fatal(fmt.Errorf("parse icon: %w", err))
		}
		entries = append(entries, iconEntries...)
	}

	entries = append(entries, resourceEntry{
		typeID: rtVersion,
		resID:  1,
		data:   buildVersionInfo(ver),
	})

	if *manifestPath != "" {
		manifestBytes, err := os.ReadFile(*manifestPath)
		if err != nil {
			fatal(fmt.Errorf("read manifest: %w", err))
		}
		entries = append(entries, resourceEntry{
			typeID: rtManifest,
			resID:  1,
			data:   manifestBytes,
		})
	}

	coff, err := buildCOFF(entries)
	if err != nil {
		fatal(err)
	}
	if err := os.WriteFile(*outPath, coff, 0644); err != nil {
		fatal(fmt.Errorf("write syso: %w", err))
	}
}

func fatal(err error) {
	fmt.Fprintln(os.Stderr, "winresgen:", err)
	os.Exit(1)
}

func readVersionFromFile(path string) (string, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	text := strings.TrimPrefix(string(raw), "\ufeff")
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if ok && strings.EqualFold(strings.TrimSpace(k), "version") {
			return strings.TrimSpace(v), nil
		}
	}
	return "", fmt.Errorf("version field missing in %s", path)
}

func parseVersionQuad(ver string) [4]uint16 {
	var quad [4]uint16
	clean := strings.SplitN(strings.TrimSpace(ver), "-", 2)[0]
	parts := strings.Split(clean, ".")
	for i := 0; i < 4 && i < len(parts); i++ {
		n, err := strconv.ParseUint(strings.TrimSpace(parts[i]), 10, 16)
		if err == nil {
			quad[i] = uint16(n)
		}
	}
	return quad
}

func buildIconResources(ico []byte) ([]resourceEntry, error) {
	if len(ico) < 6 {
		return nil, fmt.Errorf("icon file too small")
	}
	reserved := binary.LittleEndian.Uint16(ico[0:2])
	typ := binary.LittleEndian.Uint16(ico[2:4])
	count := binary.LittleEndian.Uint16(ico[4:6])
	if reserved != 0 || typ != 1 || count == 0 {
		return nil, fmt.Errorf("invalid ICO header")
	}
	if len(ico) < 6+int(count)*16 {
		return nil, fmt.Errorf("truncated ICO directory")
	}

	var entries []resourceEntry
	var grp bytes.Buffer
	_ = binary.Write(&grp, binary.LittleEndian, uint16(0))
	_ = binary.Write(&grp, binary.LittleEndian, uint16(1))
	_ = binary.Write(&grp, binary.LittleEndian, count)

	for i := uint16(0); i < count; i++ {
		dirOff := 6 + int(i)*16
		bytesInRes := binary.LittleEndian.Uint32(ico[dirOff+8 : dirOff+12])
		imageOffset := binary.LittleEndian.Uint32(ico[dirOff+12 : dirOff+16])
		if uint64(imageOffset)+uint64(bytesInRes) > uint64(len(ico)) {
			return nil, fmt.Errorf("icon %d out of bounds", i)
		}
		iconID := i + 1
		img := make([]byte, bytesInRes)
		copy(img, ico[imageOffset:imageOffset+bytesInRes])
		entries = append(entries, resourceEntry{
			typeID: rtIcon,
			resID:  iconID,
			data:   img,
		})
		grp.Write(ico[dirOff : dirOff+12])
		_ = binary.Write(&grp, binary.LittleEndian, iconID)
	}

	entries = append(entries, resourceEntry{
		typeID: rtGroupIcon,
		resID:  1,
		data:   grp.Bytes(),
	})
	return entries, nil
}

func utf16Z(s string) []byte {
	units := utf16.Encode([]rune(s))
	units = append(units, 0)
	buf := make([]byte, len(units)*2)
	for i, u := range units {
		binary.LittleEndian.PutUint16(buf[i*2:i*2+2], u)
	}
	return buf
}

func pad4(buf *bytes.Buffer) {
	for buf.Len()%4 != 0 {
		buf.WriteByte(0)
	}
}

func pad4Block(buf *bytes.Buffer, headerLen int) {
	for (headerLen+buf.Len())%4 != 0 {
		buf.WriteByte(0)
	}
}

func buildVersionBlock(key string, valLen uint16, typ uint16, value []byte, children ...[]byte) []byte {
	var body bytes.Buffer
	body.Write(utf16Z(key))
	pad4Block(&body, 6)
	if len(value) > 0 {
		body.Write(value)
		if len(children) > 0 {
			pad4Block(&body, 6)
		}
	}
	for i, child := range children {
		pad4Block(&body, 6)
		body.Write(child)
		if i < len(children)-1 {
			pad4Block(&body, 6)
		}
	}
	totalLen := uint16(6 + body.Len())
	var out bytes.Buffer
	_ = binary.Write(&out, binary.LittleEndian, totalLen)
	_ = binary.Write(&out, binary.LittleEndian, valLen)
	_ = binary.Write(&out, binary.LittleEndian, typ)
	out.Write(body.Bytes())
	return out.Bytes()
}

func buildVersionInfo(ver string) []byte {
	quad := parseVersionQuad(ver)
	verStr := fmt.Sprintf("%d.%d.%d.%d", quad[0], quad[1], quad[2], quad[3])

	var fixed bytes.Buffer
	fixedFields := []uint32{
		vsFixedFileInfoSig,
		vsFixedFileInfoStruct,
		uint32(quad[0])<<16 | uint32(quad[1]),
		uint32(quad[2])<<16 | uint32(quad[3]),
		uint32(quad[0])<<16 | uint32(quad[1]),
		uint32(quad[2])<<16 | uint32(quad[3]),
		0x0000003F,
		0,
		vosNTWindows32,
		vftApp,
		0,
		0,
		0,
	}
	for _, f := range fixedFields {
		_ = binary.Write(&fixed, binary.LittleEndian, f)
	}

	kvPairs := [][2]string{
		{"CompanyName", defaultCompany},
		{"FileDescription", defaultDescription},
		{"FileVersion", verStr},
		{"InternalName", defaultProductName},
		{"OriginalFilename", defaultOriginalFilename},
		{"ProductName", defaultProductName},
		{"ProductVersion", ver},
	}
	var stringNodes [][]byte
	for _, kv := range kvPairs {
		valBytes := utf16Z(kv[1])
		wordCount := uint16(len(valBytes) / 2)
		stringNodes = append(stringNodes, buildVersionBlock(kv[0], wordCount, 1, valBytes))
	}

	stringTable := buildVersionBlock(resourceLangCodePage, 0, 1, nil, stringNodes...)
	stringFileInfo := buildVersionBlock("StringFileInfo", 0, 1, nil, stringTable)

	var transVal bytes.Buffer
	_ = binary.Write(&transVal, binary.LittleEndian, langENUS)
	_ = binary.Write(&transVal, binary.LittleEndian, uint16(0x04B0))
	varNode := buildVersionBlock("Translation", 4, 0, transVal.Bytes())
	varFileInfo := buildVersionBlock("VarFileInfo", 0, 1, nil, varNode)

	return buildVersionBlock("VS_VERSION_INFO", uint16(fixed.Len()), 0, fixed.Bytes(), stringFileInfo, varFileInfo)
}

func writeResDirHeader(buf *bytes.Buffer, idEntries uint16) {
	_ = binary.Write(buf, binary.LittleEndian, uint32(0)) // Characteristics
	_ = binary.Write(buf, binary.LittleEndian, uint32(0)) // TimeDateStamp
	_ = binary.Write(buf, binary.LittleEndian, uint16(0)) // MajorVersion
	_ = binary.Write(buf, binary.LittleEndian, uint16(0)) // MinorVersion
	_ = binary.Write(buf, binary.LittleEndian, uint16(0)) // NumberOfNamedEntries
	_ = binary.Write(buf, binary.LittleEndian, idEntries) // NumberOfIdEntries
}

func buildCOFF(entries []resourceEntry) ([]byte, error) {
	if len(entries) == 0 {
		return nil, fmt.Errorf("no resource entries")
	}

	// Group by typeID ascending, then resID ascending.
	byType := map[uint16][]resourceEntry{}
	for _, e := range entries {
		byType[e.typeID] = append(byType[e.typeID], e)
	}
	typeIDs := make([]uint16, 0, len(byType))
	for t := range byType {
		typeIDs = append(typeIDs, t)
		sort.Slice(byType[t], func(i, j int) bool {
			return byType[t][i].resID < byType[t][j].resID
		})
	}
	sort.Slice(typeIDs, func(i, j int) bool { return typeIDs[i] < typeIDs[j] })

	totalLeaves := len(entries)
	rootSize := 16 + len(typeIDs)*8
	typeDirOffset := rootSize
	typeDirsTotal := 0
	for _, t := range typeIDs {
		typeDirsTotal += 16 + len(byType[t])*8
	}
	langDirOffset := typeDirOffset + typeDirsTotal
	langDirsTotal := totalLeaves * (16 + 8)
	dataEntryOffset := langDirOffset + langDirsTotal
	dataEntriesTotal := totalLeaves * 16
	blobsOffset := dataEntryOffset + dataEntriesTotal

	var rsrc bytes.Buffer
	// 1. Root directory
	writeResDirHeader(&rsrc, uint16(len(typeIDs)))
	curTypeOff := uint32(typeDirOffset)
	for _, t := range typeIDs {
		_ = binary.Write(&rsrc, binary.LittleEndian, uint32(t))
		_ = binary.Write(&rsrc, binary.LittleEndian, dirFlag|curTypeOff)
		curTypeOff += uint32(16 + len(byType[t])*8)
	}

	// 2. Type directories
	curLangOff := uint32(langDirOffset)
	for _, t := range typeIDs {
		items := byType[t]
		writeResDirHeader(&rsrc, uint16(len(items)))
		for _, item := range items {
			_ = binary.Write(&rsrc, binary.LittleEndian, uint32(item.resID))
			_ = binary.Write(&rsrc, binary.LittleEndian, dirFlag|curLangOff)
			curLangOff += 24
		}
	}

	// 3. Language directories
	curDataOff := uint32(dataEntryOffset)
	for _, t := range typeIDs {
		for range byType[t] {
			writeResDirHeader(&rsrc, 1)
			_ = binary.Write(&rsrc, binary.LittleEndian, uint32(langENUS))
			_ = binary.Write(&rsrc, binary.LittleEndian, curDataOff)
			curDataOff += 16
		}
	}

	// 4. Data entries + relocations + aligned data blobs
	type reloc struct {
		virtualAddr uint32
		symIdx      uint32
		typ         uint16
	}
	var relocs []reloc
	var blobs bytes.Buffer
	curBlobOff := uint32(blobsOffset)
	for _, t := range typeIDs {
		for _, item := range byType[t] {
			entryPos := uint32(rsrc.Len())
			relocs = append(relocs, reloc{
				virtualAddr: entryPos,
				symIdx:      0,
				typ:         imageRelAMD64Addr32NB,
			})
			_ = binary.Write(&rsrc, binary.LittleEndian, curBlobOff)
			_ = binary.Write(&rsrc, binary.LittleEndian, uint32(len(item.data)))
			_ = binary.Write(&rsrc, binary.LittleEndian, uint32(0))
			_ = binary.Write(&rsrc, binary.LittleEndian, uint32(0))

			blobs.Write(item.data)
			pad4(&blobs)
			curBlobOff = uint32(blobsOffset + blobs.Len())
		}
	}
	rsrc.Write(blobs.Bytes())

	// Assemble COFF object: FileHeader (20) + SectionHeader (40) + .rsrc + Relocs + Symbol (18) + StringTable (4)
	rsrcBytes := rsrc.Bytes()
	rawOffset := uint32(20 + 40)
	relocOffset := rawOffset + uint32(len(rsrcBytes))
	symOffset := relocOffset + uint32(len(relocs)*10)

	var out bytes.Buffer
	// COFF File Header (20 bytes)
	_ = binary.Write(&out, binary.LittleEndian, imageFileMachineAMD64)
	_ = binary.Write(&out, binary.LittleEndian, uint16(1)) // NumberOfSections
	_ = binary.Write(&out, binary.LittleEndian, uint32(0)) // TimeDateStamp
	_ = binary.Write(&out, binary.LittleEndian, symOffset)
	_ = binary.Write(&out, binary.LittleEndian, uint32(1)) // NumberOfSymbols
	_ = binary.Write(&out, binary.LittleEndian, uint16(0)) // SizeOfOptionalHeader
	_ = binary.Write(&out, binary.LittleEndian, uint16(0)) // Characteristics

	// Section Header ".rsrc" (40 bytes)
	var secName [8]byte
	copy(secName[:], ".rsrc")
	out.Write(secName[:])
	_ = binary.Write(&out, binary.LittleEndian, uint32(0)) // VirtualSize
	_ = binary.Write(&out, binary.LittleEndian, uint32(0)) // VirtualAddress
	_ = binary.Write(&out, binary.LittleEndian, uint32(len(rsrcBytes)))
	_ = binary.Write(&out, binary.LittleEndian, rawOffset)
	_ = binary.Write(&out, binary.LittleEndian, relocOffset)
	_ = binary.Write(&out, binary.LittleEndian, uint32(0)) // PointerToLinenumbers
	_ = binary.Write(&out, binary.LittleEndian, uint16(len(relocs)))
	_ = binary.Write(&out, binary.LittleEndian, uint16(0)) // NumberOfLinenumbers
	_ = binary.Write(&out, binary.LittleEndian, imageScnCntInitData|imageScnMemRead)

	// Section raw data
	out.Write(rsrcBytes)

	// Relocations (10 bytes each)
	for _, r := range relocs {
		_ = binary.Write(&out, binary.LittleEndian, r.virtualAddr)
		_ = binary.Write(&out, binary.LittleEndian, r.symIdx)
		_ = binary.Write(&out, binary.LittleEndian, r.typ)
	}

	// Symbol table: 1 symbol for ".rsrc" (18 bytes)
	out.Write(secName[:])
	_ = binary.Write(&out, binary.LittleEndian, uint32(0)) // Value
	_ = binary.Write(&out, binary.LittleEndian, int16(1))  // SectionNumber (1-based)
	_ = binary.Write(&out, binary.LittleEndian, uint16(0)) // Type
	out.WriteByte(imageSymClassStatic)
	out.WriteByte(0) // NumberOfAuxSymbols

	// String table size (4 bytes)
	_ = binary.Write(&out, binary.LittleEndian, uint32(4))

	return out.Bytes(), nil
}
