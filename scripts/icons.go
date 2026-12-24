//go:build ignore

// Regenerate Dayguild icons from branding/sun.svg on Linux with
// CGO_ENABLED=1 go run scripts/icons.go. Pass -check to check generated files.
package main

/*
// These small stable C ABIs need only the runtime libraries on Debian.
#cgo linux LDFLAGS: -l:librsvg-2.so.2 -l:libcairo.so.2 -l:libgobject-2.0.so.0 -l:libwebp.so.7
#include <stdint.h>
#include <stddef.h>
#include <stdlib.h>
typedef struct { double x, y, width, height; } Viewport;
extern void* rsvg_handle_new_from_data(const unsigned char*, size_t, void*);
extern int rsvg_handle_render_document(void*,void*,const Viewport*,void*);
extern void g_object_unref(void*);
extern void* cairo_image_surface_create_for_data(unsigned char*,int,int,int,int);
extern void cairo_surface_destroy(void*);
extern void cairo_surface_flush(void*);
extern void* cairo_create(void*);
extern void cairo_destroy(void*);
extern size_t WebPEncodeLosslessRGBA(const unsigned char*,int,int,int,unsigned char**);
extern void WebPFree(void*);
static int raster(unsigned char* doc, size_t len, unsigned char* pixels,int size,double fraction) {
 void* svg=rsvg_handle_new_from_data(doc,len,NULL);
 if (!svg) return 0;
 void* surface=cairo_image_surface_create_for_data(pixels,0,size,size,size*4);
 void* ctx=cairo_create(surface);
 double width=size*fraction,pad=(size-width)/2;
 Viewport rect={pad,pad,width,width};
 int ok=rsvg_handle_render_document(svg,ctx,&rect,NULL);
 cairo_surface_flush(surface);
 cairo_destroy(ctx);
 cairo_surface_destroy(surface);
 g_object_unref(svg);
 // Native ARGB32 with premultiplied alpha to Go RGBA.
 uint32_t *p=(uint32_t*)pixels;
 for (int i=0;i<size*size;++i) {
  uint32_t v=p[i];pixels[i*4]=v>>16;pixels[i*4+1]=v>>8;
  pixels[i*4+2]=v;pixels[i*4+3]=v>>24;
 }
 return ok;
}
*/
import "C"
import (
	"bytes"
	"encoding/binary"
	"flag"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"os"
	"path/filepath"
	"unsafe"
)

var check = flag.Bool("check", false, "fail on missing or stale generated assets")
var svg []byte
var count int

func must(err error) {
	if err != nil {
		panic(err)
	}
}
func file(path string, body []byte) {
	count++
	if *check {
		actual, err := os.ReadFile(path)
		must(err)
		if !bytes.Equal(body, actual) {
			panic(path + " is stale. Run go run scripts/icons.go")
		}
		return
	}
	must(os.MkdirAll(filepath.Dir(path), 0755))
	must(os.WriteFile(path, body, 0644))
}
func ptr(v []byte) *C.uchar { return (*C.uchar)(unsafe.Pointer(&v[0])) }
func sun(size int, fraction float64, opaque bool) *image.RGBA {
	im := image.NewRGBA(image.Rect(0, 0, size, size))
	if C.raster(ptr(svg), C.size_t(len(svg)), ptr(im.Pix), C.int(size), C.double(fraction)) == 0 {
		panic("cannot render sun.svg")
	}
	if opaque {
		canvas := image.NewRGBA(im.Bounds())
		draw.Draw(canvas, canvas.Bounds(), image.NewUniform(color.RGBA{255, 249, 239, 255}), image.Point{}, draw.Src)
		draw.Draw(canvas, canvas.Bounds(), im, image.Point{}, draw.Over)
		return canvas
	}
	return im
}
func rasterPNG(size int, fraction float64, opaque bool) []byte {
	var b bytes.Buffer
	must(png.Encode(&b, sun(size, fraction, opaque)))
	return b.Bytes()
}
func legacyWebp() []byte {
	im := sun(512, 1, false)
	pix := image.NewNRGBA(im.Bounds())
	draw.Draw(pix, pix.Bounds(), im, image.Point{}, draw.Src)
	var encoded *C.uchar
	n := C.WebPEncodeLosslessRGBA(ptr(pix.Pix), 512, 512, 512*4, &encoded)
	if n == 0 {
		panic("WebP encoding failed")
	}
	defer C.WebPFree(unsafe.Pointer(encoded))
	return C.GoBytes(unsafe.Pointer(encoded), C.int(n))
}
func favicon() []byte {
	sizes := []int{16, 32, 48, 64, 128, 256}
	b := make([]byte, 6+16*len(sizes))
	b[2] = 1
	b[4] = byte(len(sizes))
	for i, size := range sizes {
		layer := rasterPNG(size, 1, false)
		h := b[6+i*16:]
		h[0] = byte(size)
		h[1] = byte(size)
		h[4] = 1
		h[6] = 32
		binary.LittleEndian.PutUint32(h[8:], uint32(len(layer)))
		binary.LittleEndian.PutUint32(h[12:], uint32(len(b)))
		b = append(b, layer...)
	}
	return b
}
func macIcon() []byte {
	b := []byte("icns\x00\x00\x00\x00")
	for _, layer := range []struct {
		code string
		size int
	}{{"icp4", 16}, {"icp5", 32}, {"icp6", 64}, {"ic07", 128}, {"ic08", 256}, {"ic09", 512}, {"ic10", 1024}, {"ic11", 32}, {"ic12", 64}, {"ic13", 256}, {"ic14", 512}} {
		content := rasterPNG(layer.size, .83, false)
		b = append(b, layer.code...)
		b = binary.BigEndian.AppendUint32(b, uint32(len(content)+8))
		b = append(b, content...)
	}
	binary.BigEndian.PutUint32(b[4:], uint32(len(b)))
	return b
}
func main() {
	flag.Parse()
	var err error
	svg, err = os.ReadFile("branding/sun.svg")
	must(err)
	if !bytes.Contains(svg, []byte(`viewBox="0 0 96 96"`)) {
		panic("Expected the square Dayguild sun")
	}
	aliases := legacyWebp()
	ico := favicon()
	for _, root := range []string{"marketing/", "web/public/"} {
		for _, name := range []string{"assets/dayguild-mark.svg", "assets/strata-mark.svg", "favicon.svg"} {
			file(root+name, svg)
		}
		file(root+"assets/strata-sculpture.webp", aliases)
		file(root+"favicon.ico", ico)
		file(root+"favicon-32.png", rasterPNG(32, 1, false))
		file(root+"apple-touch-icon.png", rasterPNG(180, .76, true))
		for _, size := range []int{192, 512} {
			file(fmt.Sprintf("%sicon-%d.png", root, size), rasterPNG(size, .76, true))
		}
	}
	file("web/public/assets/strata-favicon.svg", svg)
	file("web/public/assets/strata-wordmark.svg", []byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 169 44"><text x="0" y="34" font-family="sans-serif" font-weight="700" font-size="32" fill="#171714">Dayguild</text></svg>`))
	file("branding/Dayguild.icns", macIcon())
	file("branding/dayguild.png", rasterPNG(256, .9, false))
	ios := "mobile/ios/Dayguild/Assets.xcassets/"
	file(ios+"Contents.json", []byte("{\"info\":{\"version\":1,\"author\":\"xcode\"}}\n"))
	file(ios+"AppIcon.appiconset/Contents.json", []byte(`{"images":[{"filename":"Dayguild.png","idiom":"universal","platform":"ios","size":"1024x1024"}],"info":{"version":1,"author":"xcode"}}
`))
	file(ios+"AppIcon.appiconset/Dayguild.png", rasterPNG(1024, .75, true))
	android := "mobile/android/app/src/main/res/"
	for _, bucket := range []struct {
		label string
		size  int
	}{{"mdpi", 108}, {"hdpi", 162}, {"xhdpi", 216}, {"xxhdpi", 324}, {"xxxhdpi", 432}} {
		file(android+"drawable-"+bucket.label+"/dayguild_sun.png", rasterPNG(bucket.size, .59, false))
		file(android+"drawable-"+bucket.label+"/ic_notification.png", rasterPNG(bucket.size*24/108, .9, false))
		file(android+"mipmap-"+bucket.label+"/ic_launcher.png", rasterPNG(bucket.size*48/108, .75, true))
	}
	file(android+"values/dayguild_colors.xml", []byte(`<resources><color name="dayguild_paper">#FFF9EF</color></resources>
`))
	for _, version := range []string{"v26", "v33"} {
		mono := ""
		if version == "v33" {
			mono = "    <monochrome android:drawable=\"@drawable/dayguild_sun\"/>\n"
		}
		file(android+"mipmap-anydpi-"+version+"/ic_launcher.xml", []byte(`<adaptive-icon xmlns:android="http://schemas.android.com/apk/res/android">
    <background android:drawable="@color/dayguild_paper"/>
    <foreground android:drawable="@drawable/dayguild_sun"/>
`+mono+"</adaptive-icon>\n"))
	}
	fmt.Printf("Dayguild sun • %d generated assets (check=%t)\n", count, *check)
}
