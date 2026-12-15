package lsp

import (
	"fmt"
	"github.com/Azedevco/KotlineLSP/internal/kotlin"
	"github.com/Azedevco/KotlineLSP/internal/text"
	"io"
	"log"
	"math/rand"
	"os"
	"strings"
	"testing"
)

func TestMutate(t *testing.T) {
	root := os.Getenv("MUTATE_ROOT")
	if root == "" {
		t.Skip()
	}
	s := NewServer(nil, io.Discard, log.New(io.Discard, "", 0))
	s.ws.LoadDir(root, 1<<30)
	s.loadLibrariesSync(root, func(string, ...any) {})
	rng := rand.New(rand.NewSource(1))
	type res struct{ total, hit int }
	stats := map[string]*res{"member": {}, "name": {}}
	missed := []string{}
	for _, f := range s.ws.Files() {
		if strings.HasSuffix(f.URI, ".kts") || strings.Contains(f.URI, "/build/") {
			continue
		}
		base := len(s.diagnostics(f))
		_ = base
		code := f.Code()
		var cands []int
		for j, tk := range code {
			if tk.Kind == kotlin.Ident && f.DeclAtName(tk.Start) == nil && len(tk.Text) > 2 {
				cands = append(cands, j)
			}
		}
		rng.Shuffle(len(cands), func(a, b int) { cands[a], cands[b] = cands[b], cands[a] })
		if len(cands) > 6 {
			cands = cands[:6]
		}
		for _, j := range cands {
			tk := code[j]
			// skip import/package lines
			inHdr := tk.Start < f.AST.PackageEnd
			for _, im := range f.AST.Imports {
				if tk.Start >= im.Start && tk.Start < im.End {
					inHdr = true
				}
			}
			if inHdr {
				continue
			}
			kind := "name"
			if j > 0 && code[j-1].Kind == kotlin.Op && (code[j-1].Text == "." || code[j-1].Text == "?.") {
				kind = "member"
			}
			src := f.Doc.Text
			mut := src[:tk.End] + "Qz" + src[tk.End:]
			nf := s.ws.Update(text.New(f.URI, 1, mut), false)
			found := false
			for _, d := range s.diagnostics(nf) {
				if d.Code == "UNRESOLVED_REFERENCE" && strings.Contains(d.Message, tk.Text+"Qz") {
					found = true
				}
			}
			stats[kind].total++
			if found {
				stats[kind].hit++
			} else if len(missed) < 400 {
				line := strings.Count(src[:tk.Start], "\n") + 1
				missed = append(missed, fmt.Sprintf("%s %s:%d %s", kind, f.URI[strings.LastIndex(f.URI, "/")+1:], line, tk.Text))
			}
		}
		s.ws.Update(text.New(f.URI, 0, f.Doc.Text), false)
	}
	for k, v := range stats {
		t.Logf("%s: %d/%d detected (%.0f%%)", k, v.hit, v.total, 100*float64(v.hit)/float64(max(v.total, 1)))
	}
	os.WriteFile(os.Getenv("MUTATE_OUT"), []byte(strings.Join(missed, "\n")), 0o644)
}
