package platform

/*
#cgo CFLAGS: -x objective-c -fobjc-arc
#cgo LDFLAGS: -framework Foundation -framework Vision -framework ImageIO -framework CoreGraphics
#include <stdlib.h>

// 在 sight_darwin.m 里
char *sightLook(const void *data, int size);
*/
import "C"

import (
	"encoding/json"
	"errors"
	"unsafe"
)

// CanLook：这台电脑能不能认图。用的是系统自带的 Vision，在本机算，不联网。
const CanLook = true

// Look 在一张图里找人脸和人。data 是 JPG、PNG、WebP 之类的文件内容。
func Look(data []byte) (*Sight, error) {
	if len(data) == 0 {
		return nil, errors.New("没有图片")
	}
	p := C.sightLook(unsafe.Pointer(&data[0]), C.int(len(data)))
	if p == nil {
		return nil, errors.New("这张图打不开，或者系统没有认出来")
	}
	defer C.free(unsafe.Pointer(p))
	var raw struct{ Faces, Upper, Full [][4]float64 }
	if err := json.Unmarshal([]byte(C.GoString(p)), &raw); err != nil {
		return nil, err
	}
	box := func(in [][4]float64) (out []Box) {
		for _, b := range in {
			out = append(out, Box{b[0], b[1], b[2], b[3]})
		}
		return out
	}
	return &Sight{box(raw.Faces), box(raw.Upper), box(raw.Full)}, nil
}
