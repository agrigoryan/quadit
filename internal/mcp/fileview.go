package mcp

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"unicode/utf8"
)

// The file_view tool: a look at a file the caller may see, in a form a
// model can take in. An image, or a clip with its sheet of stills, comes
// back as a picture; a text file as its text; anything else as its details.

// FileViewMost is the most of a file file_view reads. The server serves a
// file's bytes to the tools (a path under /f/) only this far, so a look at
// a large file never reads it whole; every preview the server makes, and
// every image too small to need one, is smaller than this.
const FileViewMost = 4 << 20

// textViewMost is the most of a text file file_view shows: the start of a
// long log is what a look needs, and a model's context is not a file's.
const textViewMost = 64 << 10

// pictureTypes are the types of picture an MCP client takes as an image.
var pictureTypes = []string{"image/png", "image/jpeg", "image/gif", "image/webp"}

// viewedFile is what file_view reads of a file's details.
type viewedFile struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	ContentType string `json:"content_type"`
	Size        int64  `json:"size"`
	State       string `json:"state"`
	URL         string `json:"url"`
	PreviewURL  string `json:"preview_url"`
}

func toolFileView(c caller, a map[string]any) (string, bool) {
	fileID := argText(a, "id")
	out, ok := c.callAPI("GET", "/files/"+url.PathEscape(fileID), nil, nil)
	if !ok {
		return out, false
	}
	var f viewedFile
	if err := json.Unmarshal([]byte(out), &f); err != nil {
		return out, false
	}
	about := fmt.Sprintf("%s (%s, %d bytes)", f.Name, f.ContentType, f.Size)
	notViewable := func(why string) (string, bool) {
		return fmt.Sprintf("%s: not viewable here, %s. It is at %s", about, why, f.URL), true
	}
	switch {
	case f.URL == "":
		return about + ": its upload is not complete", true
	case textType(f.ContentType):
		if f.Size == 0 {
			return about + ": empty", true
		}
		// Any name but preview is the file itself, whatever it is called.
		data, ok := c.callAPI("GET", "/f/"+url.PathEscape(f.ID)+"/original", nil, nil)
		if !ok {
			return data, false
		}
		shown := data[:min(len(data), textViewMost)]
		cut := int64(len(shown)) < f.Size
		if cut {
			// The cut may fall inside a character: end before it.
			for i := len(shown) - 1; i >= 0 && i > len(shown)-utf8.UTFMax; i-- {
				if utf8.RuneStart(shown[i]) {
					if !utf8.FullRuneInString(shown[i:]) {
						shown = shown[:i]
					}
					break
				}
			}
		}
		if !utf8.ValidString(shown) {
			return notViewable("as it is not UTF-8 text")
		}
		if cut {
			return fmt.Sprintf("%s, cut: its first %d bytes\n\n%s", about, len(shown), shown), true
		}
		return about + "\n\n" + shown, true
	case f.PreviewURL != "" || strings.HasPrefix(f.ContentType, "image/") && f.Size < FileViewMost:
		// The preview of an image that has none is the image itself.
		data, ok := c.callAPI("GET", "/f/"+url.PathEscape(f.ID)+"/preview", nil, nil)
		if !ok {
			return data, false
		}
		if len(data) >= FileViewMost || !isPicture(data) {
			return notViewable("as its picture is not of a kind an agent can look at")
		}
		return pictureMark + data, true
	}
	return notViewable("only images, clips with a sheet of stills, and text are")
}

// isPicture reports whether data is a picture of a type MCP clients show.
func isPicture(data string) bool {
	return slices.Contains(pictureTypes, http.DetectContentType([]byte(data)))
}

// textType reports whether a file of this type is text to read.
func textType(contentType string) bool {
	base, _, _ := strings.Cut(contentType, ";")
	switch {
	case strings.HasPrefix(base, "text/"), strings.HasSuffix(base, "+json"), strings.HasSuffix(base, "+xml"):
		return true
	}
	switch base {
	case "application/json", "application/xml", "application/yaml", "application/x-yaml", "application/javascript", "application/toml":
		return true
	}
	return false
}
