package media

import (
	"bytes"
	"encoding/binary"
	"math"
	"os"
	"path/filepath"
	"testing"
)

// 手工拼一个只有帧表的 MP4。批注的时间码全靠从这里读出来的帧率，读错了所有批注都会对不上画面。

// box 是 MP4 里的一块：长度、类型、内容。
func box(typ string, parts ...any) []byte {
	var b bytes.Buffer
	for _, p := range parts {
		if err := binary.Write(&b, binary.BigEndian, p); err != nil {
			panic(err)
		}
	}
	return append(binary.BigEndian.AppendUint32(nil, uint32(8+b.Len())), append([]byte(typ), b.Bytes()...)...)
}

// track 是一条轨。v1 表示时间用 64 位存（时长特别长的文件），stts 是一段段的帧数和每帧的时长。
func track(handler string, v1 bool, timescale uint32, stts ...[2]uint32) []byte {
	mdhd := box("mdhd", uint32(0), uint32(11), uint32(22), timescale, uint32(33), uint32(0))
	if v1 {
		mdhd = box("mdhd", uint32(1<<24), uint64(11), uint64(22), timescale, uint64(33), uint32(0))
	}
	stsd := box("stsd", uint32(0), uint32(1), box("avc1", [24]byte{}, uint16(1920), uint16(1080), [50]byte{}))
	return box("trak", box("tkhd", [84]byte{}), box("mdia", mdhd,
		box("hdlr", uint32(0), uint32(0), []byte(handler), [12]byte{}, []byte("名字\x00")),
		box("minf", box("vmhd", [12]byte{}), box("stbl", stsd, box("stts", uint32(0), uint32(len(stts)), stts)))))
}

func TestProbeMP4(t *testing.T) {
	dir := t.TempDir()
	probe := func(name string, parts ...[]byte) (mp4Info, error) {
		p := filepath.Join(dir, name+".mp4")
		if err := os.WriteFile(p, bytes.Join(parts, nil), 0o644); err != nil {
			t.Fatal(err)
		}
		return probeMP4(p)
	}
	ftyp, mdat := box("ftyp", []byte("isom"), uint32(0)), box("mdat", [100]byte{})
	big := append([]byte{0, 0, 0, 1, 'm', 'd', 'a', 't', 0, 0, 0, 0, 0, 0, 0, 116}, make([]byte, 100)...) // 素材超过 4 GB 时长度另外用 64 位存
	sound := track("soun", false, 48000, [2]uint32{500, 1024})

	for name, c := range map[string]struct {
		video    []byte
		fps      float64
		frames   int
		duration float64
		vfr      bool
	}{
		"23.976": {track("vide", false, 24000, [2]uint32{240, 1001}), 24000.0 / 1001, 240, 10.01, false},
		"25":     {track("vide", true, 12800, [2]uint32{100, 512}), 25, 100, 4, false},
		"29.97":  {track("vide", false, 30000, [2]uint32{100, 1001}, [2]uint32{200, 1001}), 30000.0 / 1001, 300, 10.01, false},
		// 最后一帧的时长常常不一样，偶尔有一两帧也不要紧，都不算可变帧率
		"最后一帧短": {track("vide", false, 30000, [2]uint32{299, 1001}, [2]uint32{1, 500}), 30000.0 / 1001, 300, (299*1001 + 500) / 30000.0, false},
		"有一帧长":  {track("vide", false, 25, [2]uint32{100, 1}, [2]uint32{1, 2}, [2]uint32{100, 1}), 25, 201, 202.0 / 25, false},
		// 手机、录屏的可变帧率：按最多的那种算
		"可变帧率": {track("vide", false, 600, [2]uint32{30, 25}, [2]uint32{50, 20}, [2]uint32{20, 40}), 30, 100, 2550.0 / 600, true},
	} {
		for layout, parts := range map[string][][]byte{
			"帧表在前": {ftyp, box("moov", box("mvhd", [100]byte{}), sound, c.video), mdat},
			"帧表在后": {ftyp, big, box("moov", box("mvhd", [100]byte{}), c.video, sound)},
		} {
			got, err := probe("a", parts...)
			if err != nil {
				t.Errorf("%s，%s：%v", name, layout, err)
				continue
			}
			if math.Abs(got.fps-c.fps) > 1e-9 || got.frames != c.frames || math.Abs(got.duration-c.duration) > 1e-9 || got.vfr != c.vfr {
				t.Errorf("%s，%s：读到 %v fps、%d 帧、%v 秒、可变帧率=%v，应该是 %v、%d、%v、%v",
					name, layout, got.fps, got.frames, got.duration, got.vfr, c.fps, c.frames, c.duration, c.vfr)
			}
			if got.codec != "avc1" || got.width != 1920 || got.height != 1080 {
				t.Errorf("%s，%s：编码和尺寸不对：%q %d×%d", name, layout, got.codec, got.width, got.height)
			}
		}
	}

	if _, err := probe("只有声音", ftyp, box("moov", sound), mdat); err == nil {
		t.Error("没有视频轨应该报错")
	}
	// 还没导出完、坏掉的文件：可以读不出来，不能崩溃
	whole := bytes.Join([][]byte{ftyp, box("moov", track("vide", false, 24000, [2]uint32{240, 1001}))}, nil)
	for n := range len(whole) {
		if _, err := probe("半截", whole[:n]); err == nil {
			t.Fatalf("只有前 %d 个字节，应该报错", n)
		}
	}
}
