package theme

import (
	"os"
	"runtime"

	"gioui.org/font"
	"gioui.org/font/gofont"
	"gioui.org/font/opentype"
)

// LoadFontCollection loads system CJK and monospace fonts with gofont fallback
// so Chinese UI text and tabular IP/numeric columns render cleanly without bloating the binary.
func LoadFontCollection() []font.FontFace {
	collection := append([]font.FontFace(nil), gofont.Collection()...)

	for _, path := range candidateSystemFontPaths() {
		data, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		faces, err := opentype.ParseCollection(data)
		if err != nil || len(faces) == 0 {
			continue
		}
		collection = append(faces, collection...)
		break
	}

	for _, path := range candidateMonoFontPaths() {
		data, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		faces, err := opentype.ParseCollection(data)
		if err != nil || len(faces) == 0 {
			continue
		}
		collection = append(faces, collection...)
		break
	}

	return collection
}

func candidateSystemFontPaths() []string {
	switch runtime.GOOS {
	case "windows":
		return []string{
			`C:\Windows\Fonts\msyh.ttc`,
			`C:\Windows\Fonts\msyhl.ttc`,
			`C:\Windows\Fonts\simhei.ttf`,
			`C:\Windows\Fonts\simsun.ttc`,
		}
	case "darwin":
		return []string{
			"/System/Library/Fonts/PingFang.ttc",
			"/System/Library/Fonts/STHeiti Light.ttc",
		}
	default:
		return []string{
			"/usr/share/fonts/opentype/noto/NotoSansCJK-Regular.ttc",
			"/usr/share/fonts/noto-cjk/NotoSansCJK-Regular.ttc",
			"/usr/share/fonts/truetype/wqy/wqy-zenhei.ttc",
		}
	}
}

func candidateMonoFontPaths() []string {
	switch runtime.GOOS {
	case "windows":
		return []string{
			`C:\Windows\Fonts\consola.ttf`,
			`C:\Windows\Fonts\cour.ttf`,
		}
	case "darwin":
		return []string{
			"/System/Library/Fonts/SFNSMono.ttf",
			"/System/Library/Fonts/Menlo.ttc",
		}
	default:
		return []string{
			"/usr/share/fonts/truetype/dejavu/DejaVuSansMono.ttf",
			"/usr/share/fonts/truetype/liberation/LiberationMono-Regular.ttf",
		}
	}
}
