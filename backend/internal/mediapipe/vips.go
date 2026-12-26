package mediapipe

/*
#cgo pkg-config: vips
#include <vips/vips.h>
#include <string.h>

static int lv_init(void) { return vips_init("luminavault"); }

// Loaders can evaluate lazily and outlive the Go call. Tie the compressed
// buffer's lifetime to the source image, including any libvips cache refs.
static VipsImage *lv_load(const void *p, size_t len) {
	void *owned = g_malloc(len);
	memcpy(owned, p, len);
	VipsImage *src = vips_image_new_from_buffer(owned, len, "", NULL);
	if (!src) {
		g_free(owned);
		vips_error_clear();
		return NULL;
	}
	g_object_set_data_full(G_OBJECT(src), "lv-source", owned, g_free);
	VipsImage *rotated = NULL;
	if (vips_autorot(src, &rotated, NULL))
		vips_error_clear();
	g_object_unref(src);
	return rotated;
}

static const void *lv_blob(VipsImage *in, const char *key, size_t *len) {
	const void *p = NULL;
	if (vips_image_get_typeof(in, key) && vips_image_get_blob(in, key, &p, len))
		vips_error_clear();
	return p;
}

static void *lv_pixels(VipsImage *in, int edge, int *w, int *h, int *bands, size_t *len) {
	VipsImage *small = NULL, *rgb = NULL;
	void *out = NULL;
	if (edge > 0 && (vips_image_get_width(in) > edge || vips_image_get_height(in) > edge)) {
		if (vips_thumbnail_image(in, &small, edge,
			"height", edge, "size", VIPS_SIZE_DOWN, NULL)) goto done;
		in = small;
	}
	if (vips_colourspace(in, &rgb, VIPS_INTERPRETATION_sRGB, NULL)) goto done;
	*w = vips_image_get_width(rgb);
	*h = vips_image_get_height(rgb);
	*bands = vips_image_get_bands(rgb);
	if ((*bands == 3 || *bands == 4) && (int64_t)*w * *h <= 100000000)
		out = vips_image_write_to_memory(rgb, len);
done:
	if (rgb) g_object_unref(rgb);
	if (small) g_object_unref(small);
	if (!out) vips_error_clear();
	return out;
}

static int lv_free_blob(void *data, void *unused) {
	g_free(data);
	return 0;
}

// A new pixel-only image cannot inherit EXIF, orientation, XMP, IPTC or
// loader-specific fields. ICC is the only metadata copied to the encoder.
static void *lv_save(const void *pixels, size_t n, int w, int h, int bands,
	const void *icc, size_t icclen, int format, int quality, size_t *len) {
	VipsImage *im = vips_image_new_from_memory_copy(pixels, n, w, h, bands, VIPS_FORMAT_UCHAR);
	if (!im) {
		vips_error_clear();
		return NULL;
	}
	if (icclen) {
		void *profile = g_malloc(icclen);
		memcpy(profile, icc, icclen);
		vips_image_set_blob(im, VIPS_META_ICC_NAME, lv_free_blob, profile, icclen);
	}
	void *out = NULL;
	int rc;
	switch (format) {
	case 1: rc = vips_jpegsave_buffer(im, &out, len, "Q", quality, "strip", !icclen, NULL); break;
	case 2: rc = vips_pngsave_buffer(im, &out, len, "strip", !icclen, NULL); break;
	default: rc = vips_webpsave_buffer(im, &out, len, "Q", quality, "strip", !icclen, NULL);
	}
	g_object_unref(im);
	if (rc) {
		g_free(out);
		vips_error_clear();
		return NULL;
	}
	return out;
}
*/
import "C"

import (
	"errors"
	"image"
	"sync"
	"unsafe"
)

var initVips = sync.OnceValue(func() error {
	if C.lv_init() != 0 {
		return errors.New("libvips initialization failed")
	}
	return nil
})

type photo struct {
	width, height  int
	icc, exif, xmp []byte
	images         []*image.NRGBA
}

func readPhoto(data []byte, edges ...int) (*photo, error) {
	if err := initVips(); err != nil {
		return nil, err
	}
	p, err := load(data, edges)
	if err != nil {
		if preview := embeddedJPEG(data); preview != nil {
			return load(preview, edges)
		}
	}
	return p, err
}

func blob(src *C.VipsImage, key string) []byte {
	name := C.CString(key)
	defer C.free(unsafe.Pointer(name))
	var n C.size_t
	ptr := C.lv_blob(src, name, &n)
	if ptr == nil || n > 1<<30 {
		return nil
	}
	return C.GoBytes(ptr, C.int(n))
}

func load(data []byte, edges []int) (*photo, error) {
	if len(data) == 0 {
		return nil, errors.New("photo is empty")
	}
	src := C.lv_load(unsafe.Pointer(&data[0]), C.size_t(len(data)))
	if src == nil {
		return nil, errors.New("photo could not be decoded")
	}
	defer C.g_object_unref(C.gpointer(unsafe.Pointer(src)))
	p := &photo{width: int(C.vips_image_get_width(src)), height: int(C.vips_image_get_height(src))}
	if len(edges) == 0 {
		p.exif = blob(src, "exif-data")
		p.xmp = blob(src, "xmp-data")
		return p, nil
	}
	p.icc = blob(src, "icc-profile-data")
	if len(p.icc) != 0 {
		// Resize in the source RGB space. Avoid transforming profile-tagged
		// samples to sRGB and then labeling them with the original profile.
		name := C.CString("icc-profile-data")
		C.vips_image_remove(src, name)
		C.free(unsafe.Pointer(name))
	}
	for _, edge := range edges {
		img, err := raster(src, edge)
		if err != nil {
			return nil, err
		}
		p.images = append(p.images, img)
	}
	return p, nil
}

func raster(src *C.VipsImage, edge int) (*image.NRGBA, error) {
	var w, h, bands C.int
	var n C.size_t
	ptr := C.lv_pixels(src, C.int(edge), &w, &h, &bands, &n)
	if ptr == nil {
		return nil, errors.New("photo pixels could not be read")
	}
	defer C.g_free(C.gpointer(ptr))
	if int(n) != int(w)*int(h)*int(bands) {
		return nil, errors.New("unexpected photo pixel format")
	}
	img := image.NewNRGBA(image.Rect(0, 0, int(w), int(h)))
	srcBytes := unsafe.Slice((*byte)(ptr), int(n))
	if bands == 4 {
		copy(img.Pix, srcBytes)
	} else {
		for i, j := 0, 0; i < len(srcBytes); i, j = i+3, j+4 {
			img.Pix[j], img.Pix[j+1], img.Pix[j+2], img.Pix[j+3] = srcBytes[i], srcBytes[i+1], srcBytes[i+2], 255
		}
	}
	return img, nil
}

func save(img *image.NRGBA, icc []byte, format string, quality int) ([]byte, error) {
	var kind C.int
	data := img.Pix
	bands := 4
	switch format {
	case "jpeg":
		kind, bands = 1, 3
		// Composite alpha over white for JPEG.
		data = make([]byte, img.Rect.Dx()*img.Rect.Dy()*3)
		for i, j := 0, 0; j < len(data); i, j = i+4, j+3 {
			a := int(img.Pix[i+3])
			for c := range 3 {
				data[j+c] = byte(255 - (a*(255-int(img.Pix[i+c]))+127)/255)
			}
		}
	case "png":
		kind = 2
	case "webp":
	default:
		return nil, errors.New("unsupported photo output format")
	}
	var n C.size_t
	ptr := C.lv_save(unsafe.Pointer(&data[0]), C.size_t(len(data)), C.int(img.Rect.Dx()), C.int(img.Rect.Dy()), C.int(bands),
		unsafe.Pointer(unsafe.SliceData(icc)), C.size_t(len(icc)), kind, C.int(quality), &n)
	if ptr == nil {
		return nil, errors.New("photo encoding failed")
	}
	defer C.g_free(C.gpointer(ptr))
	if n > 1<<31-1 {
		return nil, errors.New("encoded photo is too large")
	}
	return cleanHeaders(C.GoBytes(ptr, C.int(n)), format)
}
