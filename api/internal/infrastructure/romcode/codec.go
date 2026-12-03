package romcode

import (
	"bytes"
	"compress/flate"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"hash/crc32"
	"io"
	"net/url"
	"regexp"
	"strings"
	"sync"

	"retromancy/api/internal/domain"
	"retromancy/api/internal/infrastructure/htmlutil"
	"retromancy/api/internal/infrastructure/netsec"
)

const (
	// Prefix identifies v1 compact RetroOrb ROM reference codes (providers 0..3).
	Prefix = "RO1-"
	// PrefixV2 identifies v2 compact RetroOrb ROM reference codes (5th+ registered or dynamic providers).
	PrefixV2 = "RO2-"

	v2FlagDynamic       = uint8(1 << 0)
	v2FlagReserved      = uint8(1 << 1)
	flagCompressed      = uint8(1 << 2)
	flagHasSuffix       = uint8(1 << 3)
	flagHasPrefix       = uint8(1 << 4)
	flagHasFile         = uint8(1 << 5)
	flagV2Format        = uint8(0x40)
	flagVersionMask     = uint8(0xC0)
	maxEncodedLength    = 512
	maxDecompressedSize = 2048
)

var sourceIDRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,31}$`)

var presetDict = []byte(
	"game-boy-advance/playstation-2/nintendo-ds/super-nintendo/nintendo-64/" +
		"playstation-portable/nintendo-game-boy/gameboy-advance/sega-genesis/" +
		"nintendo-3ds/playstation/nintendo-gameboy/gamecube/nintendo-wii/" +
		"pokemon-super-mario-zelda-sonic-dragon-ball-final-fantasy-resident-evil-" +
		"god-of-war-grand-theft-auto-metal-gear-castlevania-metroid-kirby-donkey-kong-" +
		"crash-bandicoot-street-fighter-mortal-kombat-mega-man-need-for-speed-" +
		"-version-usa-europe-japan-rev-1-rom-.html",
)

// ProviderSpec defines compact URL prefix/suffix stripping rules for a ROM source.
type ProviderSpec struct {
	ID         uint8
	Source     string
	Host       string
	Domain     string
	PathPrefix string
	PathSuffix string
}

var (
	specsMu   sync.RWMutex
	specsByID = map[uint8]ProviderSpec{
		0: {ID: 0, Source: "romsfun", Host: "romsfun.com", Domain: "romsfun.com", PathPrefix: "roms/", PathSuffix: ".html"},
		1: {ID: 1, Source: "romspure", Host: "romspure.cc", Domain: "romspure.cc", PathPrefix: "roms/", PathSuffix: "/"},
		2: {ID: 2, Source: "romsgames", Host: "www.romsgames.net", Domain: "romsgames.net", PathPrefix: "", PathSuffix: "/"},
		3: {ID: 3, Source: "wowroms", Host: "wowroms.com", Domain: "wowroms.com", PathPrefix: "en/roms/", PathSuffix: ".html"},
	}
	specsBySource = map[string]ProviderSpec{
		"romsfun":   specsByID[0],
		"romspure":  specsByID[1],
		"romsgames": specsByID[2],
		"wowroms":   specsByID[3],
	}
	nextSpecID uint8 = 4
)

// RegisterProviderSpec registers (or updates) a compact URL specification for a 5th+ provider.
func RegisterProviderSpec(source, host, domainName, pathPrefix, pathSuffix string) (ProviderSpec, bool) {
	source = strings.TrimSpace(source)
	host = strings.ToLower(strings.TrimSpace(host))
	domainName = strings.ToLower(strings.TrimSpace(domainName))
	if !sourceIDRe.MatchString(source) || host == "" || domainName == "" {
		return ProviderSpec{}, false
	}

	specsMu.Lock()
	defer specsMu.Unlock()

	if existing, ok := specsBySource[source]; ok {
		updated := ProviderSpec{
			ID:         existing.ID,
			Source:     source,
			Host:       host,
			Domain:     domainName,
			PathPrefix: pathPrefix,
			PathSuffix: pathSuffix,
		}
		specsByID[existing.ID] = updated
		specsBySource[source] = updated
		return updated, true
	}

	if nextSpecID == 0 {
		return ProviderSpec{}, false
	}
	id := nextSpecID
	nextSpecID++
	spec := ProviderSpec{
		ID:         id,
		Source:     source,
		Host:       host,
		Domain:     domainName,
		PathPrefix: pathPrefix,
		PathSuffix: pathSuffix,
	}
	specsByID[id] = spec
	specsBySource[source] = spec
	return spec, true
}

func lookupBySource(source string) (ProviderSpec, bool) {
	specsMu.RLock()
	spec, ok := specsBySource[source]
	specsMu.RUnlock()
	return spec, ok
}

func lookupByID(id uint8) (ProviderSpec, bool) {
	specsMu.RLock()
	spec, ok := specsByID[id]
	specsMu.RUnlock()
	return spec, ok
}

// DecodedRef represents the parsed identity extracted from a compact RO1/RO2 code.
type DecodedRef struct {
	Code      string
	Source    string
	GameURL   string
	FileIndex int
	HasFile   bool
	FileHash  [2]byte
}

// FilenameHash computes a stable 16-bit digest of a normalized ROM filename.
func FilenameHash(filename string) [2]byte {
	sanitized := strings.ToLower(netsec.SanitizeFilename(&filename, "download.zip"))
	sum := sha256.Sum256([]byte(sanitized))
	return [2]byte{sum[0], sum[1]}
}

// Encode packs provider, relative game path, file index, and filename digest into the unified RO1-... format (v2 wire layout).
func Encode(source, gameURL string, fileIndex int, filename string) (string, error) {
	if fileIndex < 0 {
		return "", domain.BadRequest("Arquivo inválido.")
	}

	spec, hasSpec := lookupBySource(source)
	if !hasSpec {
		return encodeDynamicV2(source, gameURL, fileIndex, filename)
	}

	if !htmlutil.ValidateGameURL(gameURL, spec.Domain) {
		return "", domain.BadRequest("URL inválida para esta fonte.")
	}

	parsed, err := url.Parse(gameURL)
	if err != nil {
		return "", domain.BadRequest("URL inválida para esta fonte.")
	}
	rel := strings.TrimPrefix(parsed.EscapedPath(), "/")
	if parsed.RawQuery != "" {
		rel += "?" + parsed.RawQuery
	}

	flags := flagV2Format
	if spec.PathPrefix != "" && strings.HasPrefix(rel, spec.PathPrefix) {
		rel = strings.TrimPrefix(rel, spec.PathPrefix)
		flags |= flagHasPrefix
	}
	if spec.PathSuffix != "" && strings.HasSuffix(rel, spec.PathSuffix) {
		rel = strings.TrimSuffix(rel, spec.PathSuffix)
		flags |= flagHasSuffix
	}

	rawPath := []byte(rel)
	pathPayload := rawPath
	if deflated, err := compressWithDict(rawPath); err == nil && len(deflated) < len(rawPath) {
		pathPayload = deflated
		flags |= flagCompressed
	}

	flags |= flagHasFile
	var idxBuf [binary.MaxVarintLen64]byte
	idxLen := binary.PutUvarint(idxBuf[:], uint64(fileIndex))
	fileHash := FilenameHash(filename)

	totalLen := 1 + 1 + idxLen + 2 + len(pathPayload) + 2
	packet := make([]byte, 0, totalLen)
	packet = append(packet, flags, spec.ID)
	packet = append(packet, idxBuf[:idxLen]...)
	packet = append(packet, fileHash[0], fileHash[1])
	packet = append(packet, pathPayload...)

	crc := uint16(crc32.ChecksumIEEE(packet) & 0xFFFF)
	packet = append(packet, byte(crc>>8), byte(crc))

	return Prefix + base64.RawURLEncoding.EncodeToString(packet), nil
}

func encodeDynamicV2(source, gameURL string, fileIndex int, filename string) (string, error) {
	source = strings.TrimSpace(source)
	if !sourceIDRe.MatchString(source) {
		return "", domain.BadRequest("Fonte inválida.")
	}
	host, rel, ok := parseDynamicHTTPSURL(gameURL)
	if !ok {
		return "", domain.BadRequest("URL inválida para esta fonte.")
	}

	flags := flagV2Format | v2FlagDynamic | flagHasFile
	rawCombined := []byte(source + "\x00" + host + "/" + rel)
	payload := rawCombined
	if deflated, err := compressWithDict(rawCombined); err == nil && len(deflated) < len(rawCombined) {
		payload = deflated
		flags |= flagCompressed
	}

	var idxBuf [binary.MaxVarintLen64]byte
	idxLen := binary.PutUvarint(idxBuf[:], uint64(fileIndex))
	fileHash := FilenameHash(filename)

	totalLen := 1 + idxLen + 2 + len(payload) + 2
	packet := make([]byte, 0, totalLen)
	packet = append(packet, flags)
	packet = append(packet, idxBuf[:idxLen]...)
	packet = append(packet, fileHash[0], fileHash[1])
	packet = append(packet, payload...)

	crc := uint16(crc32.ChecksumIEEE(packet) & 0xFFFF)
	packet = append(packet, byte(crc>>8), byte(crc))

	return Prefix + base64.RawURLEncoding.EncodeToString(packet), nil
}

func parseDynamicHTTPSURL(rawURL string) (host, rel string, ok bool) {
	if rawURL == "" || strings.ContainsAny(rawURL, "\\#") {
		return "", "", false
	}
	for i := 0; i < len(rawURL); i++ {
		if rawURL[i] < 32 || rawURL[i] == 127 {
			return "", "", false
		}
	}
	parsed, err := url.Parse(rawURL)
	if err != nil || !strings.EqualFold(parsed.Scheme, "https") || parsed.User != nil {
		return "", "", false
	}
	hostname := strings.ToLower(parsed.Hostname())
	port := parsed.Port()
	if hostname == "" || (port != "" && port != "443") {
		return "", "", false
	}
	relPath := strings.TrimPrefix(parsed.EscapedPath(), "/")
	if parsed.RawQuery != "" {
		relPath += "?" + parsed.RawQuery
	}
	return hostname, relPath, true
}

// Decode validates checksum, unpacks RO1- or RO2- payloads, and reconstructs the verified game URL.
func Decode(code string) (DecodedRef, error) {
	trimmed := strings.TrimSpace(code)
	if len(trimmed) > maxEncodedLength {
		return DecodedRef{}, domain.BadRequest("Código de ROM inválido.")
	}

	hasRO2Prefix := false
	var encodedBody string
	switch {
	case strings.HasPrefix(trimmed, Prefix):
		encodedBody = strings.TrimPrefix(trimmed, Prefix)
	case strings.HasPrefix(trimmed, PrefixV2):
		hasRO2Prefix = true
		encodedBody = strings.TrimPrefix(trimmed, PrefixV2)
	default:
		return DecodedRef{}, domain.BadRequest("Código de ROM inválido.")
	}

	rawPacket, err := base64.RawURLEncoding.DecodeString(encodedBody)
	if err != nil || len(rawPacket) < 5 {
		return DecodedRef{}, domain.BadRequest("Código de ROM inválido.")
	}

	bodyLen := len(rawPacket) - 2
	body := rawPacket[:bodyLen]
	wantCRC := uint16(rawPacket[bodyLen])<<8 | uint16(rawPacket[bodyLen+1])
	gotCRC := uint16(crc32.ChecksumIEEE(body) & 0xFFFF)
	if wantCRC != gotCRC {
		return DecodedRef{}, domain.BadRequest("Código de ROM inválido ou corrompido.")
	}

	flags := body[0]
	versionBits := flags & flagVersionMask
	isV2 := false
	if hasRO2Prefix {
		if versionBits != 0 {
			return DecodedRef{}, domain.BadRequest("Versão do código de ROM não suportada.")
		}
		isV2 = true
	} else {
		switch versionBits {
		case flagV2Format:
			isV2 = true
		case 0:
			isV2 = false
		default:
			return DecodedRef{}, domain.BadRequest("Versão do código de ROM não suportada.")
		}
	}

	if isV2 && (flags&v2FlagDynamic) != 0 {
		return decodeDynamicV2(trimmed, flags, body[1:])
	}

	var spec ProviderSpec
	cursor := 1
	if isV2 {
		if (flags&v2FlagReserved) != 0 || len(body) < 6 {
			return DecodedRef{}, domain.BadRequest("Código de ROM inválido.")
		}
		specID := body[1]
		found, ok := lookupByID(specID)
		if !ok {
			return DecodedRef{}, domain.BadRequest("Fonte desconhecida no código de ROM.")
		}
		spec = found
		cursor = 2
	} else {
		spec, _ = lookupByID(flags & 0x03)
	}

	fileIndex, hasFile, fileHash, nextCursor, ok := readFileMetadata(flags, body, cursor)
	if !ok {
		return DecodedRef{}, domain.BadRequest("Código de ROM inválido.")
	}

	pathBytes := body[nextCursor:]
	if len(pathBytes) == 0 {
		return DecodedRef{}, domain.BadRequest("Código de ROM inválido.")
	}

	relPath, err := unpackPayload(flags, pathBytes)
	if err != nil {
		return DecodedRef{}, err
	}

	if (flags & flagHasPrefix) != 0 {
		relPath = spec.PathPrefix + relPath
	}
	if (flags & flagHasSuffix) != 0 {
		relPath += spec.PathSuffix
	}

	gameURL := "https://" + spec.Host + "/" + strings.TrimPrefix(relPath, "/")
	if !htmlutil.ValidateGameURL(gameURL, spec.Domain) {
		return DecodedRef{}, domain.BadRequest("Código de ROM contém URL inválida.")
	}

	return DecodedRef{
		Code:      trimmed,
		Source:    spec.Source,
		GameURL:   gameURL,
		FileIndex: fileIndex,
		HasFile:   hasFile,
		FileHash:  fileHash,
	}, nil
}

func decodeDynamicV2(trimmed string, flags uint8, rest []byte) (DecodedRef, error) {
	if (flags & (v2FlagReserved | flagHasPrefix | flagHasSuffix)) != 0 {
		return DecodedRef{}, domain.BadRequest("Código de ROM inválido.")
	}
	fileIndex, hasFile, fileHash, nextCursor, ok := readFileMetadata(flags, rest, 0)
	if !ok || nextCursor >= len(rest) {
		return DecodedRef{}, domain.BadRequest("Código de ROM inválido.")
	}
	unpacked, err := unpackPayload(flags, rest[nextCursor:])
	if err != nil {
		return DecodedRef{}, err
	}
	sep := strings.IndexByte(unpacked, 0)
	if sep <= 0 || sep+1 >= len(unpacked) {
		return DecodedRef{}, domain.BadRequest("Código de ROM inválido.")
	}
	source := unpacked[:sep]
	hostAndPath := unpacked[sep+1:]
	if !sourceIDRe.MatchString(source) {
		return DecodedRef{}, domain.BadRequest("Código de ROM inválido.")
	}
	gameURL := "https://" + hostAndPath
	if _, _, validURL := parseDynamicHTTPSURL(gameURL); !validURL {
		return DecodedRef{}, domain.BadRequest("Código de ROM contém URL inválida.")
	}
	return DecodedRef{
		Code:      trimmed,
		Source:    source,
		GameURL:   gameURL,
		FileIndex: fileIndex,
		HasFile:   hasFile,
		FileHash:  fileHash,
	}, nil
}

func readFileMetadata(flags uint8, buf []byte, cursor int) (fileIndex int, hasFile bool, fileHash [2]byte, nextCursor int, ok bool) {
	hasFile = (flags & flagHasFile) != 0
	if !hasFile {
		return 0, false, [2]byte{}, cursor, true
	}
	if cursor >= len(buf) {
		return 0, false, [2]byte{}, 0, false
	}
	parsedIdx, readBytes := binary.Uvarint(buf[cursor:])
	if readBytes <= 0 || parsedIdx > 10_000 {
		return 0, false, [2]byte{}, 0, false
	}
	cursor += readBytes
	if cursor+2 >= len(buf) {
		return 0, false, [2]byte{}, 0, false
	}
	fileHash = [2]byte{buf[cursor], buf[cursor+1]}
	return int(parsedIdx), true, fileHash, cursor + 2, true
}

func unpackPayload(flags uint8, raw []byte) (string, error) {
	if (flags & flagCompressed) == 0 {
		return string(raw), nil
	}
	inflated, err := decompressWithDict(raw)
	if err != nil {
		return "", domain.BadRequest("Código de ROM inválido.")
	}
	return string(inflated), nil
}

func compressWithDict(input []byte) ([]byte, error) {
	var buf bytes.Buffer
	w, err := flate.NewWriterDict(&buf, flate.BestCompression, presetDict)
	if err != nil {
		return nil, err
	}
	if _, err := w.Write(input); err != nil {
		return nil, err
	}
	if err := w.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func decompressWithDict(input []byte) ([]byte, error) {
	r := flate.NewReaderDict(bytes.NewReader(input), presetDict)
	defer r.Close()
	out, err := io.ReadAll(io.LimitReader(r, maxDecompressedSize+1))
	if err != nil || len(out) == 0 || len(out) > maxDecompressedSize {
		return nil, domain.BadRequest("Código de ROM inválido.")
	}
	return out, nil
}
