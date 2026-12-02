package media

import (
	"encoding/binary"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"math"
	"os"
	"path/filepath"
	"strings"
)

// VideoDimensions reads display dimensions from an MP4/MOV container without
// invoking ffmpeg. Telegram exports sometimes omit width/height from
// result.json, but the viewer still needs the real aspect ratio before the
// video has loaded.
func VideoDimensions(path string) (width, height int) {
	w, h, _ := VideoMetadata(path)
	return w, h
}

// VideoDuration reads rounded duration in seconds from an MP4/MOV container
// header without invoking ffmpeg.
func VideoDuration(path string) int {
	_, _, dur := VideoMetadata(path)
	return dur
}

// VideoMetadata reads display dimensions and rounded duration in seconds from
// an MP4/MOV container in a single pass without invoking ffmpeg.
func VideoMetadata(path string) (width, height, durationSeconds int) {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".mp4", ".m4v", ".mov", ".3gp":
		return mp4Metadata(path)
	default:
		return 0, 0, 0
	}
}

func ImageDimensions(path string) (width, height int) {
	f, err := os.Open(path)
	if err != nil {
		return 0, 0
	}
	defer f.Close()
	cfg, _, err := image.DecodeConfig(f)
	if err != nil {
		return 0, 0
	}
	return cfg.Width, cfg.Height
}

func mp4Metadata(path string) (width, height, durationSeconds int) {
	f, err := os.Open(path)
	if err != nil {
		return 0, 0, 0
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return 0, 0, 0
	}
	var meta mp4Probe
	scanMP4Boxes(f, 0, info.Size(), 0, &meta)
	return meta.width, meta.height, meta.duration
}

type mp4Probe struct {
	width    int
	height   int
	hasDims  bool
	duration int
	hasDur   bool
}

func scanMP4Boxes(f *os.File, start, end int64, depth int, out *mp4Probe) {
	if depth > 6 || start < 0 || end <= start || (out.hasDims && out.hasDur) {
		return
	}
	offset := start
	for offset+8 <= end && !(out.hasDims && out.hasDur) {
		var head [8]byte
		if _, err := f.ReadAt(head[:], offset); err != nil {
			return
		}
		size := int64(binary.BigEndian.Uint32(head[:4]))
		kind := string(head[4:8])
		header := int64(8)
		if size == 1 {
			var large [8]byte
			if _, err := f.ReadAt(large[:], offset+8); err != nil {
				return
			}
			size = int64(binary.BigEndian.Uint64(large[:]))
			header = 16
		} else if size == 0 {
			size = end - offset
		}
		if size < header || offset+size > end {
			return
		}
		payload := offset + header
		payloadEnd := offset + size
		switch kind {
		case "moov", "trak":
			scanMP4Boxes(f, payload, payloadEnd, depth+1, out)
		case "mvhd":
			if !out.hasDur {
				if dur, ok := parseMvhdDuration(f, payload, payloadEnd); ok {
					out.duration = dur
					out.hasDur = true
				}
			}
		case "tkhd":
			if !out.hasDims {
				if w, h, ok := parseTkhd(f, payload, payloadEnd); ok {
					out.width, out.height = w, h
					out.hasDims = true
				}
			}
		}
		offset = payloadEnd
	}
}

func parseMvhdDuration(f *os.File, start, end int64) (int, bool) {
	length := end - start
	if length < 20 || length > 4096 {
		return 0, false
	}
	var buf [32]byte
	n := int64(len(buf))
	if length < n {
		n = length
	}
	if _, err := f.ReadAt(buf[:n], start); err != nil {
		return 0, false
	}
	version := buf[0]
	var timescale uint32
	var rawDur uint64
	switch version {
	case 0:
		if n < 20 {
			return 0, false
		}
		timescale = binary.BigEndian.Uint32(buf[12:16])
		rawDur = uint64(binary.BigEndian.Uint32(buf[16:20]))
	case 1:
		if n < 32 {
			return 0, false
		}
		timescale = binary.BigEndian.Uint32(buf[20:24])
		rawDur = binary.BigEndian.Uint64(buf[24:32])
	default:
		return 0, false
	}
	if timescale == 0 || rawDur == 0 {
		return 0, false
	}
	sec := int(math.Round(float64(rawDur) / float64(timescale)))
	if sec < 1 {
		sec = 1
	}
	return sec, true
}

func parseTkhd(f *os.File, start, end int64) (width, height int, ok bool) {
	length := end - start
	if length < 8 || length > 4096 {
		return 0, 0, false
	}
	payload := make([]byte, length)
	if _, err := f.ReadAt(payload, start); err != nil {
		return 0, 0, false
	}
	tail := payload[len(payload)-8:]
	w := int(binary.BigEndian.Uint32(tail[:4]) >> 16)
	h := int(binary.BigEndian.Uint32(tail[4:]) >> 16)
	if w <= 0 || h <= 0 {
		return 0, 0, false
	}
	// tkhd ends with the 3x3 transform followed by width/height. A 90/270
	// degree transform means the displayed video is portrait even when the
	// coded track reports landscape dimensions.
	if len(payload) >= 44 {
		matrix := payload[len(payload)-44 : len(payload)-8]
		a := int32(binary.BigEndian.Uint32(matrix[0:4]))
		b := int32(binary.BigEndian.Uint32(matrix[4:8]))
		c := int32(binary.BigEndian.Uint32(matrix[12:16]))
		d := int32(binary.BigEndian.Uint32(matrix[16:20]))
		if a == 0 && d == 0 && (b != 0 || c != 0) {
			w, h = h, w
		}
	}
	return w, h, true
}
