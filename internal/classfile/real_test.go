package classfile

import (
	"archive/zip"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"testing"
)

func load(t *testing.T, jar, entry string) *Class {
	zr, err := zip.OpenReader(jar)
	if err != nil {
		t.Skip(err)
	}
	defer zr.Close()
	for _, f := range zr.File {
		if f.Name == entry {
			rc, _ := f.Open()
			b, _ := io.ReadAll(rc)
			rc.Close()
			c, err := Parse(b)
			if err != nil {
				t.Fatal(err)
			}
			return c
		}
	}
	t.Fatalf("no %s", entry)
	return nil
}
func ts(t *Type) string {
	if t == nil {
		return "<nil>"
	}
	s := t.Class
	if t.IsParam {
		s = fmt.Sprintf("T#%d%s", t.TypeParam, t.ParamName)
	}
	if len(t.Args) > 0 {
		s += "<"
		for _, a := range t.Args {
			if a.Star {
				s += "*,"
			} else {
				s += ts(a.Type) + ","
			}
		}
		s += ">"
	}
	if t.Nullable {
		s += "?"
	}
	if t.Alias != "" {
		s += "(alias " + t.Alias + ")"
	}
	if t.ExtFun {
		s += "[ext]"
	}
	if t.Suspend {
		s += "[suspend]"
	}
	return s
}
func TestReal(t *testing.T) {
	m3, _ := filepath.Glob(os.Getenv("HOME") + "/.cache/kotlin-lsp/maven/androidx/compose/material3/material3-android/*/*.classes.jar")
	for _, e := range []string{"androidx/compose/material3/MaterialTheme.class", "androidx/compose/material3/Shapes.class"} {
		c := load(t, m3[0], e)
		k, err := DecodeClass(c.Kotlin)
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("%s flags=%d kind=%d comp=%q supers=%d", k.Name, k.Flags, k.Flags.ClassKind(), k.Companion, len(k.Supertypes))
		for _, p := range k.Properties {
			t.Logf("  val %s: %s vis=%d", p.Name, ts(p.Return), p.Flags.Visibility())
		}
		for _, f := range k.Functions {
			t.Logf("  fun %s(%d) : %s", f.Name, len(f.Params), ts(f.Return))
		}
		for _, f := range k.Constructors {
			s := ""
			for _, p := range f.Params {
				s += p.Name + ":" + ts(p.Type) + fmt.Sprint(p.HasDefault) + ", "
			}
			t.Logf("  init(%s)", s)
		}
	}
	c := load(t, m3[0], "androidx/compose/material3/ButtonKt.class")
	p, err := DecodePackage(c.Kotlin)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range p.Functions[:3] {
		s := ""
		for _, x := range f.Params {
			s += x.Name + ":" + ts(x.Type) + ", "
		}
		t.Logf("fun %s(%s): %s recv=%s", f.Name, s, ts(f.Return), ts(f.Receiver))
	}
	ui, _ := filepath.Glob(os.Getenv("HOME") + "/.cache/kotlin-lsp/maven/androidx/compose/foundation/foundation-layout-android/*/*.classes.jar")
	c = load(t, ui[0], "androidx/compose/foundation/layout/RowScope.class")
	k, _ := DecodeClass(c.Kotlin)
	for _, f := range k.Functions {
		t.Logf("RowScope fun %s recv=%s ret=%s", f.Name, ts(f.Receiver), ts(f.Return))
	}
	a := load(t, os.Getenv("HOME")+"/.cache/kotlin-lsp/android/android-37.jar", "android/os/Bundle.class")
	t.Logf("Bundle super=%s ifaces=%v methods=%d kotlin=%v", a.Super, a.Interfaces, len(a.Methods), a.Kotlin != nil)
}

func TestBuiltins(t *testing.T) {
	js, _ := filepath.Glob(os.Getenv("HOME") + "/.cache/kotlin-lsp/maven/org/jetbrains/kotlin/kotlin-stdlib/2.*/kotlin-stdlib-*.jar")
	if len(js) == 0 {
		t.Skip()
	}
	zr, _ := zip.OpenReader(js[0])
	defer zr.Close()
	for _, f := range zr.File {
		if f.Name != "kotlin/kotlin.kotlin_builtins" && f.Name != "kotlin/collections/collections.kotlin_builtins" {
			continue
		}
		rc, _ := f.Open()
		b, _ := io.ReadAll(rc)
		rc.Close()
		cs, p, err := DecodeBuiltins(b)
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("%s: %d classes, pkg funcs %d", f.Name, len(cs), len(p.Functions))
		for _, c := range cs {
			if c.Name == "kotlin/String" || c.Name == "kotlin/collections/List" {
				var ns []string
				for _, fn := range c.Functions {
					ns = append(ns, fn.Name)
				}
				for _, pr := range c.Properties {
					ns = append(ns, "val "+pr.Name+":"+ts(pr.Return))
				}
				t.Logf("%s supers=%v: %v", c.Name, ts(c.Supertypes[0]), ns)
			}
		}
	}
}
