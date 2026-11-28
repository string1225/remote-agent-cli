package protocol

import "net/http"

func PreviewImageType(header []byte) string {
	switch mime := http.DetectContentType(header); mime {
	case "image/png", "image/jpeg", "image/gif", "image/webp", "image/bmp", "image/x-icon":
		return mime
	default:
		return ""
	}
}
