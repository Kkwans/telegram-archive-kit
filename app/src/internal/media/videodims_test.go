package media

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
)

func tkhdPayload(width, height int, rotate bool) []byte {
	payload := make([]byte, 44)
	matrix := payload[0:36]
	if rotate {
		binary.BigEndian.PutUint32(matrix[4:8], 1<<16)
		binary.BigEndian.PutUint32(matrix[12:16], 0xFFFF0000)
	} else {
		binary.BigEndian.PutUint32(matrix[0:4], 1<<16)
		binary.BigEndian.PutUint32(matrix[16:20], 1<<16)
	}
	binary.BigEndian.PutUint32(payload[36:40], uint32(width)<<16)
	binary.BigEndian.PutUint32(payload[40:44], uint32(height)<<16)
	return payload
}

func TestParseTkhdDimensions(t *testing.T) {
	path := filepath.Join(t.TempDir(), "track.bin")
	payload := tkhdPayload(720, 1280, false)
	if err := os.WriteFile(path, payload, 0644); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	width, height, ok := parseTkhd(f, 0, int64(len(payload)))
	if !ok || width != 720 || height != 1280 {
		t.Fatalf("dimensions = %dx%d ok=%v", width, height, ok)
	}
}

func TestParseTkhdRotatedDimensions(t *testing.T) {
	path := filepath.Join(t.TempDir(), "track.bin")
	payload := tkhdPayload(1920, 1080, true)
	if err := os.WriteFile(path, payload, 0644); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	width, height, ok := parseTkhd(f, 0, int64(len(payload)))
	if !ok || width != 1080 || height != 1920 {
		t.Fatalf("rotated dimensions = %dx%d ok=%v", width, height, ok)
	}
}

func TestParseMvhdDurationV0AndV1(t *testing.T) {
	// Version 0: timescale=1000, duration=125400 => 125s
	v0 := make([]byte, 20)
	v0[0] = 0
	binary.BigEndian.PutUint32(v0[12:16], 1000)
	binary.BigEndian.PutUint32(v0[16:20], 125400)
	p0 := filepath.Join(t.TempDir(), "mvhd0.bin")
	if err := os.WriteFile(p0, v0, 0644); err != nil {
		t.Fatal(err)
	}
	f0, _ := os.Open(p0)
	defer f0.Close()
	if dur, ok := parseMvhdDuration(f0, 0, int64(len(v0))); !ok || dur != 125 {
		t.Fatalf("v0 duration = %d ok=%v, want 125", dur, ok)
	}

	// Version 1: timescale=600, duration=360000 => 600s
	v1 := make([]byte, 32)
	v1[0] = 1
	binary.BigEndian.PutUint32(v1[20:24], 600)
	binary.BigEndian.PutUint64(v1[24:32], 360000)
	p1 := filepath.Join(t.TempDir(), "mvhd1.bin")
	if err := os.WriteFile(p1, v1, 0644); err != nil {
		t.Fatal(err)
	}
	f1, _ := os.Open(p1)
	defer f1.Close()
	if dur, ok := parseMvhdDuration(f1, 0, int64(len(v1))); !ok || dur != 600 {
		t.Fatalf("v1 duration = %d ok=%v, want 600", dur, ok)
	}
}
