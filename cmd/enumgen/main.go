// Copyright (c) 2021-2026 by Richard A. Wilkes. All rights reserved.
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, version 2.0. If a copy of the MPL was not distributed with
// this file, You can obtain one at http://mozilla.org/MPL/2.0/.
//
// This Source Code Form is "Incompatible With Secondary Licenses", as
// defined by the Mozilla Public License, version 2.0.

package main

//go:generate go run main.go

import (
	"bufio"
	"bytes"
	_ "embed"
	"flag"
	"fmt"
	"go/format"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"text/template"
	"unicode"

	"github.com/richardwilkes/toolbox/v3/errs"
	"github.com/richardwilkes/toolbox/v3/xio"
	"github.com/richardwilkes/toolbox/v3/xos"
	"github.com/richardwilkes/toolbox/v3/xstrings"
	"golang.org/x/text/cases"
	"golang.org/x/text/language"
)

const (
	genSuffix  = "_gen.go"
	modulePath = "github.com/richardwilkes/unison"
)

//go:embed enum.go.tmpl
var enumTmplData string

type enumValue struct {
	Name          string
	Key           string
	String        string
	Alt           string
	Comment       string
	Default       bool
	NoLocalize    bool
	EmptyStringOK bool
	ForceUpper    bool
}

type enumInfo struct {
	Pkg           string
	Name          string
	Desc          string
	baseType      string
	baseValue     string
	Values        []enumValue
	NonContiguous bool
}

func main() {
	rootDir := flag.String("root", "", "The `dir`ectory at the root of the Unison source tree. Defaults to the nearest "+
		"directory at or above the working directory that holds a go.mod")
	flag.Parse()
	root, err := findRepoRoot(*rootDir)
	xos.ExitIfErr(err)
	removeExistingGenFiles(root)
	processSourceTemplate(root, &enumInfo{
		Pkg:  "enums/align",
		Name: "align",
		Desc: "specifies how to align an object within its available space",
		Values: []enumValue{
			{Key: "start"},
			{Key: "middle"},
			{Key: "end"},
			{Key: "fill"},
		},
	})
	processSourceTemplate(root, &enumInfo{
		Pkg:  "enums/arcsize",
		Name: "arcsize",
		Desc: "holds the relative size of an arc",
		Values: []enumValue{
			{Key: "small"},
			{Key: "large"},
		},
	})
	processSourceTemplate(root, &enumInfo{
		Pkg:  "enums/behavior",
		Name: "behavior",
		Desc: "controls how auto-sizing of the scroll content's preferred size is handled",
		Values: []enumValue{
			{Key: "unmodified"},
			{Key: "fill", Comment: "If the content is smaller than the available space, expand it"},
			{Key: "follow", Comment: "Fix the content to the view size"},
			{Key: "hinted-fill", Comment: "Uses hints to try and fix the content to the view size, but if the resulting content is smaller than the available space, expands it"},
		},
	})
	processSourceTemplate(root, &enumInfo{
		Pkg:  "enums/blendmode",
		Name: "blendmode",
		Desc: "holds the mode used for blending pixels",
		Values: []enumValue{
			{Key: "clear"},
			{Key: "src"},
			{Key: "dst"},
			{Key: "src-over"},
			{Key: "dst-over"},
			{Key: "src-in"},
			{Key: "dst-in"},
			{Key: "src-out"},
			{Key: "dst-out"},
			{Key: "src-atop"},
			{Key: "dst-atop"},
			{Key: "xor"},
			{Key: "plus"},
			{Key: "modulate"},
			{Key: "screen"},
			{Key: "overlay"},
			{Key: "darken"},
			{Key: "lighten"},
			{Key: "color-dodge"},
			{Key: "color-burn"},
			{Key: "hard-light"},
			{Key: "soft-light"},
			{Key: "difference"},
			{Key: "exclusion"},
			{Key: "multiply"},
			{Key: "hue"},
			{Key: "saturation"},
			{Key: "color"},
			{Key: "luminosity"},
		},
	})
	processSourceTemplate(root, &enumInfo{
		Pkg:  "enums/blur",
		Name: "blur",
		Desc: "holds the type of blur to apply",
		Values: []enumValue{
			{Key: "normal"},
			{Key: "solid"},
			{Key: "outer"},
			{Key: "inner"},
		},
	})
	processSourceTemplate(root, &enumInfo{
		Pkg:  "enums/check",
		Name: "check",
		Desc: "represents the current state of something like a check box or mark",
		Values: []enumValue{
			{Key: "off"},
			{Key: "on"},
			{Key: "mixed"},
		},
	})
	processSourceTemplate(root, &enumInfo{
		Pkg:  "enums/colorchannel",
		Name: "colorchannel",
		Desc: "specifies a specific channel within an RGBA color",
		Values: []enumValue{
			{Key: "red"},
			{Key: "green"},
			{Key: "blue"},
			{Key: "alpha"},
		},
	})
	processSourceTemplate(root, &enumInfo{
		Pkg:  "enums/direction",
		Name: "direction",
		Desc: "holds the direction of a path",
		Values: []enumValue{
			{Key: "clockwise"},
			{Key: "counter-clockwise"},
		},
	})
	processSourceTemplate(root, &enumInfo{
		Pkg:      "enums/filtermode",
		Name:     "filtermode",
		Desc:     "holds the type of sampling to be done",
		baseType: "int32",
		Values: []enumValue{
			{Key: "nearest", Comment: "Single sample point (nearest neighbor)"},
			{Key: "linear", Comment: "Interpolate between 2x2 sample points (bilinear interpolation)"},
		},
	})
	processSourceTemplate(root, &enumInfo{
		Pkg:  "enums/gradienttype",
		Name: "gradienttype",
		Desc: "specifies the type of gradient to use",
		Values: []enumValue{
			{Key: "linear"},
			{Key: "radial"},
			{Key: "sweep"},
			{Key: "conical"},
		},
	})
	processSourceTemplate(root, &enumInfo{
		Pkg:  "enums/hinting",
		Name: "hinting",
		Desc: "holds the way glyphs are fitted to the pixel grid",
		Values: []enumValue{
			{Key: "none", Comment: "Not at all, as on macOS"}, //nolint:goconst // Each enum has its own keys
			{Key: "classic", Comment: "With the font's instructions, as FreeType runs them on Linux"},
			{
				Name:    "ClearType",
				Key:     "cleartype",
				String:  "ClearType",
				Comment: "With the font's instructions, as DirectWrite runs them for ClearType",
			},
		},
	})
	processSourceTemplate(root, &enumInfo{
		Pkg:  "enums/imgfmt",
		Name: "imgfmt",
		Desc: "holds the type of encoding an image was stored with",
		Values: []enumValue{
			{Key: "unknown"},
			{Key: "png", NoLocalize: true, ForceUpper: true},
			{Key: "webp", NoLocalize: true, ForceUpper: true},
			{Key: "jpeg", NoLocalize: true, ForceUpper: true},
			{Key: "gif", NoLocalize: true, ForceUpper: true},
			{Key: "ico", NoLocalize: true, ForceUpper: true},
			{Key: "wbmp", NoLocalize: true, ForceUpper: true},
			{Key: "bmp", NoLocalize: true, ForceUpper: true},
		},
	})
	processSourceTemplate(root, &enumInfo{
		Pkg:  "enums/invertstyle",
		Name: "invertstyle",
		Desc: "holds the type of image inversion",
		Values: []enumValue{
			{Key: "none"},
			{Key: "brightness"},
			{Key: "lightness"},
		},
	})
	processSourceTemplate(root, &enumInfo{
		Pkg:      "enums/mipmapmode",
		Name:     "mipmapmode",
		Desc:     "holds the type of mipmapping to be done",
		baseType: "int32",
		Values: []enumValue{
			{Key: "none", Comment: "Ignore mipmap levels, sample from the 'base'"},
			{Key: "nearest", Comment: "Sample from the nearest level"},
			{Key: "linear", Comment: "Interpolate between the two nearest levels"},
		},
	})
	processSourceTemplate(root, &enumInfo{
		Pkg:  "enums/paintstyle",
		Name: "paintstyle",
		Desc: "holds the type of painting to do",
		Values: []enumValue{
			{Key: "fill"},
			{Key: "stroke"},
			{Key: "stroke-and-fill"},
		},
	})
	processSourceTemplate(root, &enumInfo{
		Pkg:  "enums/patheffect",
		Name: "patheffect",
		Desc: "holds the 1D path effect",
		Values: []enumValue{
			{Key: "translate"},
			{Key: "rotate"},
			{Key: "morph"},
		},
	})
	processSourceTemplate(root, &enumInfo{
		Pkg:  "enums/pathop",
		Name: "pathop",
		Desc: "holds the possible operations that can be performed on a pair of paths",
		Values: []enumValue{
			{Key: "difference"},
			{Key: "intersect"},
			{Key: "union"},
			{Key: "xor"},
			{Key: "reverse-difference"},
		},
	})
	processSourceTemplate(root, &enumInfo{
		Pkg:  "enums/pointmode",
		Name: "pointmode",
		Desc: "controls how Canvas.DrawPoints() renders the points passed to it",
		Values: []enumValue{
			{Key: "points"},
			{Key: "lines"},
			{Key: "polygon"},
		},
	})
	processSourceTemplate(root, &enumInfo{
		Pkg:  "enums/role",
		Name: "role",
		Desc: "holds the semantic role a panel plays when it is presented to assistive technologies",
		Values: []enumValue{
			{Key: "auto", Comment: "Derive the role from the widget"},
			{Key: "none", Comment: "Not exposed at all; the children are promoted to the parent"},
			{Key: "window", Comment: "A top-level window"},
			{Key: "dialog", Comment: "A window that asks for a response before work can continue"},
			{Key: "group", Comment: "A generic grouping of other elements"},
			{Key: "button", Comment: "A control that performs an action when pressed"},
			{Key: "toggle-button", String: "Toggle Button", Comment: "A button that stays in an on or off state"},
			{
				Key:     "disclosure-triangle",
				String:  "Disclosure Triangle",
				Comment: "A control that shows or hides the children of a row",
			},
			{Key: "check-box", String: "Check Box", Comment: "A control with an on, off, or mixed state"},
			{Key: "radio-button", String: "Radio Button", Comment: "One choice within a mutually exclusive set"},
			{Key: "link", Comment: "A control that navigates somewhere else"},
			{Key: "label", Comment: "Static text that cannot be edited"},
			{Key: "heading", Comment: "Static text that introduces a section; Level holds its depth"},
			{Key: "paragraph", Comment: "A block of static text within a document"},
			{
				Key:     "block-quote",
				String:  "Block Quote",
				Comment: "A quoted passage within a document; Name holds an alert's title",
			},
			{Key: "code", Comment: "A block of preformatted source code"},
			{Key: "text-field", String: "Text Field", Comment: "A single-line editable text control"},
			{Key: "text-area", String: "Text Area", Comment: "A multi-line editable text control"},
			{Key: "spin-button", String: "Spin Button", Comment: "An editable numeric control with increment and decrement"},
			{Key: "combo-box", String: "Combo Box", Comment: "An editable text control paired with a list of choices"},
			{
				Key:     "popup-button",
				String:  "Popup Button",
				Comment: "A button showing the current choice that pops up the list of choices",
			},
			{Key: "slider", Comment: "A control that picks a value from a range by position"},
			{Key: "progress-bar", String: "Progress Bar", Comment: "An indicator of how much of a task has been completed"},
			{Key: "scroll-bar", String: "Scroll Bar", Comment: "A control that scrolls something else"},
			{Key: "scroll-area", String: "Scroll Area", Comment: "A container presenting a scrollable view onto its content"},
			{Key: "separator", Comment: "A divider between elements"},
			{Key: "list", Comment: "A container of selectable items"},
			{Key: "list-item", String: "List Item", Comment: "One item within a list"},
			{Key: "table", Comment: "A container of rows divided into columns"},
			{Key: "tree", Comment: "A table whose rows form a hierarchy"},
			{Key: "row", Comment: "One row within a table or tree"},
			{Key: "cell", Comment: "One cell within a row"},
			{Key: "column-header", String: "Column Header", Comment: "The header for one column"},
			{Key: "table-header", String: "Table Header", Comment: "The container holding a table's column headers"},
			{Key: "tab-list", String: "Tab List", Comment: "A container of tabs"},
			{Key: "tab", Comment: "One tab within a tab list"},
			{Key: "tab-panel", String: "Tab Panel", Comment: "The content shown for the selected tab"},
			{Key: "menu-bar", String: "Menu Bar", Comment: "The container holding a window's top-level menus"},
			{Key: "menu", Comment: "A list of menu items"},
			{Key: "menu-item", String: "Menu Item", Comment: "One item within a menu"},
			{Key: "image", Comment: "A graphic whose name describes what it shows"},
			{Key: "color-well", String: "Color Well", Comment: "A control that shows and edits a color"},
			{Key: "tooltip", Comment: "Transient explanatory text for another element"},
			{Key: "document", Comment: "A container of rich, readable content"},
			{Key: "toolbar", Comment: "A container of frequently used controls"},
			{
				Key:     "unknown",
				Comment: "Only ever what an application asked for; unison never resolves a role to this",
			},
		},
	})
	processSourceTemplate(root, &enumInfo{
		Pkg:  "enums/side",
		Name: "side",
		Desc: "specifies which side an object should be on",
		Values: []enumValue{
			{Key: "top"},
			{Key: "left"},
			{Key: "bottom"},
			{Key: "right"},
		},
	})
	processSourceTemplate(root, &enumInfo{
		Pkg:  "enums/slant",
		Name: "slant",
		Desc: "holds the slant of a font",
		Values: []enumValue{
			{Key: "upright"},
			{Key: "italic"},
			{Key: "oblique"},
		},
	})
	processSourceTemplate(root, &enumInfo{
		Pkg:       "enums/spacing",
		Name:      "spacing",
		Desc:      "holds the text spacing of a font",
		baseValue: "iota + 1",
		Values: []enumValue{
			{Key: "ultra-condensed"},
			{Key: "extra-condensed"},
			{Key: "condensed"},
			{Key: "semi-condensed"},
			{Key: "standard", Default: true},
			{Key: "semi-expanded"},
			{Key: "expanded"},
			{Key: "extra-expanded"},
			{Key: "ultra-expanded"},
		},
	})
	processSourceTemplate(root, &enumInfo{
		Pkg:  "enums/strokecap",
		Name: "strokecap",
		Desc: "holds the style for rendering the endpoint of a stroked line",
		Values: []enumValue{
			{Key: "butt"},
			{Key: "round"},
			{Key: "square"},
		},
	})
	processSourceTemplate(root, &enumInfo{
		Pkg:  "enums/strokejoin",
		Name: "strokejoin",
		Desc: "holds the method for drawing the junction between connected line segments",
		Values: []enumValue{
			{Key: "miter"},
			{Key: "round"},
			{Key: "bevel"},
		},
	})
	processSourceTemplate(root, &enumInfo{
		Pkg:  "enums/thememode",
		Name: "thememode",
		Desc: "holds the theme display mode",
		Values: []enumValue{
			{Key: "auto", String: "Automatic"},
			{Key: "dark"},
			{Key: "light"},
		},
	})
	processSourceTemplate(root, &enumInfo{
		Pkg:  "enums/tilemode",
		Name: "tilemode",
		Desc: "holds the type of tiling to perform",
		Values: []enumValue{
			{Key: "clamp"},
			{Key: "repeat"},
			{Key: "mirror"},
			{Key: "decal"},
		},
	})
	processSourceTemplate(root, &enumInfo{
		Pkg:  "enums/trimmode",
		Name: "trimmode",
		Desc: "holds the type of trim",
		Values: []enumValue{
			{Key: "normal"},
			{Key: "inverted"},
		},
	})
	processSourceTemplate(root, &enumInfo{
		Pkg:           "enums/weight",
		Name:          "weight",
		Desc:          "holds the weight of a font",
		baseType:      "int32",
		baseValue:     "iota * 100",
		NonContiguous: true,
		Values: []enumValue{
			{Key: "invisible"},
			{Key: "thin"},
			{Key: "extra-light"},
			{Key: "light"},
			{Key: "regular", Default: true},
			{Key: "medium"},
			{Key: "semi-bold"},
			{Key: "bold"},
			{Key: "extra-bold"},
			{Key: "black"},
			{Key: "extra-black"},
		},
	})
	processSourceTemplate(root, &enumInfo{
		Pkg:  "enums/filltype",
		Name: "filltype",
		Desc: "holds the type of fill operation to perform, which affects how overlapping contours interact with each other",
		Values: []enumValue{
			{Key: "winding"},
			{Key: "even-odd"},
			{Key: "inverse-winding"},
			{Key: "inverse-even-odd"},
		},
	})
}

// findRepoRoot returns the absolute path of the Unison source tree root: dir if given, otherwise the nearest directory
// at or above the working directory holding a go.mod. Every generated file beneath the root is deleted before
// regenerating, so the root must hold the go.mod of the Unison module itself; a clone or worktree may be named
// anything.
func findRepoRoot(dir string) (string, error) {
	if dir == "" {
		wd, err := os.Getwd()
		if err != nil {
			return "", errs.Wrap(err)
		}
		dir = wd
		for !xos.FileExists(filepath.Join(dir, "go.mod")) {
			parent := filepath.Dir(dir)
			if parent == dir {
				return "", errs.New("no go.mod found at or above " + wd)
			}
			dir = parent
		}
	}
	dir, err := filepath.Abs(dir)
	if err != nil {
		return "", errs.Wrap(err)
	}
	var module string
	if module, err = readModulePath(filepath.Join(dir, "go.mod")); err != nil {
		return "", err
	}
	if module != modulePath {
		return "", errs.New(dir + " holds module " + module + " rather than " + modulePath)
	}
	return dir, nil
}

// readModulePath returns the module path declared by the go.mod file at path.
func readModulePath(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", errs.Wrap(err)
	}
	scanner := bufio.NewScanner(bytes.NewReader(data))
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) >= 2 && fields[0] == "module" {
			return strings.Trim(fields[1], "\"`"), nil
		}
	}
	return "", errs.New("no module directive in " + path)
}

// removeExistingGenFiles removes every generated file in the source tree at rootDir. Dot-prefixed directories and
// directories holding a go.mod of their own are skipped: neither is part of this module's source, and a worktree kept
// inside the tree (such as those under .claude/worktrees) is a separate checkout whose files must be left alone.
func removeExistingGenFiles(rootDir string) {
	rootPath, err := filepath.Abs(rootDir)
	xos.ExitIfErr(err)
	var root *os.Root
	root, err = os.OpenRoot(rootPath)
	xos.ExitIfErr(err)
	defer xio.CloseIgnoringErrors(root)
	xos.ExitIfErr(fs.WalkDir(root.FS(), ".", func(path string, entry fs.DirEntry, localErr error) error {
		xos.ExitIfErr(localErr)
		name := entry.Name()
		if entry.IsDir() {
			if path != "." && (strings.HasPrefix(name, ".") || xos.FileExists(filepath.Join(rootPath, path, "go.mod"))) {
				return filepath.SkipDir
			}
		} else if strings.HasSuffix(name, genSuffix) {
			xos.ExitIfErr(root.Remove(path))
		}
		return nil
	}))
}

func processSourceTemplate(rootDir string, info *enumInfo) {
	tmpl, err := template.New("enum.go.tmpl").Funcs(template.FuncMap{
		"fileLeaf":    filepath.Base,
		"wrapComment": wrapComment,
	}).Parse(enumTmplData)
	xos.ExitIfErr(err)
	var buffer bytes.Buffer
	writeGeneratedFromComment(&buffer, "enum.go.tmpl")
	xos.ExitIfErr(tmpl.Execute(&buffer, info))
	var data []byte
	if data, err = format.Source(buffer.Bytes()); err != nil {
		slog.Warn("unable to format source", "file", filepath.Join(info.Pkg, info.Name+genSuffix), "error", err)
		data = buffer.Bytes()
	}
	dir := filepath.Join(rootDir, info.Pkg)
	xos.ExitIfErr(os.MkdirAll(dir, 0o750))
	xos.ExitIfErr(os.WriteFile(filepath.Join(dir, info.Name+genSuffix), data, 0o640))
}

func writeGeneratedFromComment(w io.Writer, tmplName string) {
	_, err := fmt.Fprintf(w, "// Code generated from \"%s\" - DO NOT EDIT.\n\n", tmplName)
	xos.ExitIfErr(err)
}

func (e *enumInfo) BaseType() string {
	if e.baseType == "" {
		return "byte"
	}
	return e.baseType
}

func (e *enumInfo) BaseValue() string {
	if e.baseValue == "" {
		return "iota"
	}
	return e.baseValue
}

func (e *enumInfo) IDFor(v enumValue) string { //nolint:gocritic // OK to pass large struct by value here
	id := v.Name
	if id == "" {
		id = toIdentifier(v.Key)
	}
	if v.ForceUpper {
		id = strings.ToUpper(id)
	}
	return id
}

func (e *enumInfo) HasAlt() bool {
	for _, one := range e.Values {
		if one.Alt != "" {
			return true
		}
	}
	return false
}

func (e *enumInfo) NeedI18N() bool {
	for _, one := range e.Values {
		if !one.NoLocalize || one.Alt != "" {
			return true
		}
	}
	return false
}

func (e *enumInfo) NeedLowerBoundsCheck() bool {
	return e.baseValue != "" || (e.baseType != "" && e.baseType != "byte" && e.baseType != "uint8" &&
		e.baseType != "uint16" && e.baseType != "uint32" && e.baseType != "uint64" && e.baseType != "uint")
}

func (e *enumInfo) First() enumValue {
	return e.Values[0]
}

func (e *enumInfo) Default() enumValue {
	for _, one := range e.Values {
		if one.Default {
			return one
		}
	}
	return e.Values[0]
}

func (e *enumInfo) Last() enumValue {
	return e.Values[len(e.Values)-1]
}

func (e *enumValue) StringValue() string {
	if e.String == "" && !e.EmptyStringOK {
		key := strings.ReplaceAll(e.Key, "_", " ")
		if e.ForceUpper {
			return strings.ToUpper(key)
		}
		return cases.Title(language.AmericanEnglish).String(key)
	}
	return e.String
}

func toIdentifier(in string) string {
	var buffer strings.Builder
	useUpper := true
	for i, ch := range in {
		isUpper := ch >= 'A' && ch <= 'Z'
		isLower := ch >= 'a' && ch <= 'z'
		isDigit := ch >= '0' && ch <= '9'
		isAlpha := isUpper || isLower
		if i == 0 && !isAlpha {
			if !isDigit {
				continue
			}
			buffer.WriteString("_")
		}
		if isAlpha {
			if useUpper {
				buffer.WriteRune(unicode.ToUpper(ch))
			} else {
				buffer.WriteRune(unicode.ToLower(ch))
			}
			useUpper = false
		} else {
			if isDigit {
				buffer.WriteRune(ch)
			}
			useUpper = true
		}
	}
	return buffer.String()
}

func wrapComment(in string, cols int) string {
	return xstrings.Wrap("// ", in, cols)
}
