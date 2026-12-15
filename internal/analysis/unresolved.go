package analysis

import (
	"strings"

	"github.com/Azedevco/KotlineLSP/internal/kotlin"
)

// Unresolved-reference checks. They only report a name when the analysis is sure:
// the receiver's type is known, every class it could be (by simple name) has a fully known
// hierarchy, and no member, extension or member extension of that name could apply.

// members every enum / data class has without declaring them
var enumMembers = map[string]bool{"name": true, "ordinal": true, "compareTo": true, "declaringJavaClass": true,
	"getDeclaringClass": true, "describeConstable": true}

var anyMembers = map[string]bool{"equals": true, "hashCode": true, "toString": true}

// generatedName reports names of classes produced by build tools (Android R/BuildConfig,
// view binding, Dagger/Hilt, Room, Compose resources) that are never in sources or jars.
func generatedName(name string) bool {
	switch name {
	case "R", "BuildConfig", "Res", "Manifest":
		return true
	}
	return strings.HasSuffix(name, "Binding") || strings.HasPrefix(name, "Dagger") || strings.HasPrefix(name, "Hilt_") ||
		strings.HasSuffix(name, "_Impl") || strings.HasSuffix(name, "_Factory") || strings.HasSuffix(name, "_MembersInjector") ||
		strings.HasSuffix(name, "Directions") || strings.HasSuffix(name, "Args") && name != "Args"
}

// classCandidates returns every class-like declaration a simple type name may denote
// (type aliases followed); ok is false if the name is unknown or not a class.
func (r *Resolver) classCandidates(name string) ([]Target, bool) {
	var out []Target
	for _, t := range r.idx.typesOf(name) {
		if t.Decl.Kind == kotlin.KindTypeAlias {
			alias := BaseType(t.Decl.Type)
			if alias == name {
				continue // `typealias StringBuilder = StringBuilder`: stands for the same-named platform class
			}
			if alias == "" {
				return nil, false
			}
			r.depth++
			more, ok := r.classCandidates(alias)
			r.depth--
			if !ok || r.depth > maxDepth {
				return nil, false
			}
			out = append(out, more...)
			continue
		}
		if !IsClassLike(t.Decl) {
			return nil, false
		}
		out = append(out, t)
	}
	// prefer the standard library's declarations over the bundled partial stubs
	var real []Target
	hasLib := false
	for _, t := range out {
		if t.File != r.W.builtins && isDefaultImport(r.W.PackageOf(t.File)) {
			hasLib = true
		}
	}
	if hasLib {
		for _, t := range out {
			if t.File != r.W.builtins {
				real = append(real, t)
			}
		}
		out = real
	}
	return out, len(out) > 0
}

// complete reports whether the whole supertype hierarchy of t is known (no builtin stubs,
// which are partial, except Any).
func (r *Resolver) complete(t Target, depth int, seen map[*kotlin.Decl]bool) bool {
	if depth == 0 {
		if v, ok := r.compl[t.Decl]; ok {
			return v
		}
		v := r.completeWalk(t, depth, seen)
		if r.compl == nil {
			r.compl = map[*kotlin.Decl]bool{}
		}
		r.compl[t.Decl] = v
		return v
	}
	return r.completeWalk(t, depth, seen)
}

func (r *Resolver) completeWalk(t Target, depth int, seen map[*kotlin.Decl]bool) bool {
	if depth > maxDepth {
		return false
	}
	if seen[t.Decl] {
		return true
	}
	seen[t.Decl] = true
	if t.File == r.W.builtins {
		return t.Decl.Name == "Any"
	}
	if t.Decl.Kind == kotlin.KindEnumEntry {
		return false
	}
	if t.Decl.HasModifier("annotation") || t.Decl.HasModifier("expect") {
		return false
	}
	for _, s := range t.Decl.Supertypes {
		name := BaseType(s)
		if name == "" {
			return false
		}
		if name == "Any" {
			continue
		}
		// resolve the supertype the way Members does (by scope), so that an unrelated
		// `kotlinx.serialization.Serializable` does not hide `java.io.Serializable`
		cands := r.scopedClasses(t.File, name)
		if len(cands) == 0 {
			return false
		}
		for _, c := range cands {
			if !r.complete(c, depth+1, seen) {
				return false
			}
		}
	}
	return true
}

func (r *Resolver) hasMember(t Target, static bool, name string) bool {
	if anyMembers[name] {
		return true
	}
	if t.Decl.HasModifier("enum") && (enumMembers[name] || name == "entries" || name == "values" || name == "valueOf") {
		return true
	}
	if t.Decl.HasModifier("data") && (name == "copy" || strings.HasPrefix(name, "component")) {
		return true
	}
	for _, m := range r.Members(t) {
		if m.Decl.Name == name {
			return true
		}
	}
	if static {
		for _, m := range r.StaticMembers(t) {
			if m.Decl.Name == name {
				return true
			}
		}
	}
	return false
}

// extensionMayApply reports whether some extension `name` might apply to a receiver whose
// classes are given (conservatively true when an extension's receiver is not understood).
func (r *Resolver) extensionMayApply(f *File, typeName string, static bool, name string) bool {
	if len(r.idx.memberExtsOf(name)) > 0 {
		return true // `fun Modifier.weight()` inside RowScope etc.: depends on implicit receivers
	}
	exts := r.idx.extsOf(name)
	if len(exts) == 0 {
		return false
	}
	closure := r.typeClosure(f, typeName)
	for _, t := range exts {
		recv := BaseType(t.Decl.Receiver)
		if recv == "" || closure[recv] || isTypeParam(t.Decl, recv) || recv == "Any" {
			return true
		}
		if static && recv == "Companion" {
			return true
		}
		if _, ok := r.classCandidates(recv); !ok {
			return true // receiver type unknown to us
		}
		// receiver class may be a supertype of one of the candidates through a same-named class
		for _, c := range r.idx.typesOf(typeName) {
			if r.isSubtype(c, recv, 0) {
				return true
			}
		}
	}
	return false
}

func (r *Resolver) isSubtype(t Target, super string, depth int) bool {
	return r.isSubtypeSeen(t, super, depth, map[*kotlin.Decl]bool{})
}

func (r *Resolver) isSubtypeSeen(t Target, super string, depth int, seen map[*kotlin.Decl]bool) bool {
	if depth > maxDepth || seen[t.Decl] {
		return false
	}
	seen[t.Decl] = true
	if t.Decl.Name == super {
		return true
	}
	for _, s := range t.Decl.Supertypes {
		cands, _ := r.classCandidates(BaseType(s))
		for _, c := range cands {
			if r.isSubtypeSeen(c, super, depth+1, seen) {
				return true
			}
		}
	}
	return false
}

// certain returns the type of the expression ending at code token j, but only when every
// step to it is certain: each name resolves, overloads agree on their type, inferred types of
// variables are themselves certain, and receivers of qualified calls are certain.
func (r *Resolver) certain(f *File, j int, depth int) (TypeRef, bool) {
	ref, _, ok := r.certainFrom(f, j, depth)
	return ref, ok
}

// certainFrom also returns the index of the expression's first token.
func (r *Resolver) certainFrom(f *File, j int, depth int) (TypeRef, int, bool) {
	code := f.Code()
	if depth > 8 || j < 0 || j >= len(code) {
		return TypeRef{}, -1, false
	}
	t := code[j]
	switch t.Kind {
	case kotlin.IntLit, kotlin.FloatLit, kotlin.CharLit:
		ref := r.ExprTypeEndingAt(f, j)
		start := j
		if j > 0 && code[j-1].Kind == kotlin.Op && code[j-1].Text == "-" && (j == 1 || !endsOperand(code[j-2])) {
			start = j - 1
		}
		ref.Full = Type{Name: ref.Name}
		return ref, start, ref.Name != ""
	case kotlin.StringEnd:
		for k := j - 1; k >= 0; k-- {
			if code[k].Kind == kotlin.StringStart {
				// nested strings inside templates make this ambiguous; require a flat literal
				for m := k + 1; m < j; m++ {
					if code[m].Kind == kotlin.StringStart {
						return TypeRef{}, -1, false
					}
				}
				return TypeRef{Name: "String", Full: Type{Name: "String"}}, k, true
			}
		}
		return TypeRef{}, -1, false
	case kotlin.Keyword:
		if t.Text == "true" || t.Text == "false" {
			return TypeRef{Name: "Boolean", Full: Type{Name: "Boolean"}}, j, true
		}
		if t.Text == "this" && !(j+1 < len(code) && code[j+1].Kind == kotlin.At) {
			if ts, _, lead := r.implicitThisesLead(f, t.Start); lead && ts[0].Known() {
				return TypeRef{Name: ts[0].Name, Full: ts[0]}, j, true
			}
		}
		return TypeRef{}, -1, false // super, this@label, null, ...
	case kotlin.Op:
		if t.Text == "!!" {
			ref, st, ok := r.certainFrom(f, j-1, depth+1)
			ref.Full = ref.Full.NonNull()
			return ref, st, ok
		}
		return TypeRef{}, -1, false
	case kotlin.RBrace:
		// call with a trailing lambda: `foo { }` / `a.foo(x) { }`
		open := matchBack(code, j)
		if open <= 0 || code[open].Kind != kotlin.LBrace {
			return TypeRef{}, -1, false
		}
		cs := r.callSiteOf(f, open)
		if cs.kind != siteCall || !cs.trailing {
			return TypeRef{}, -1, false
		}
		return r.certainNameSite(f, cs.callee, depth, true, &cs)
	case kotlin.RParen:
		open := matchBack(code, j)
		if open <= 0 {
			return TypeRef{}, -1, false
		}
		prev := code[open-1]
		switch {
		case prev.Kind == kotlin.Ident:
			return r.certainNameSite(f, open-1, depth, true, &callSite{open: open, close: j, callee: open - 1})
		case prev.Kind == kotlin.Op && prev.Text == ">":
			if lt := matchAngleBack(code, open-1); lt > 0 && code[lt-1].Kind == kotlin.Ident {
				cs := &callSite{open: open, close: j, callee: lt - 1, hasTyArgs: true, typeArgs: r.parseTypeArgs(f, lt, open-1)}
				return r.certainNameSite(f, lt-1, depth, true, cs)
			}
		default:
			// parenthesized expression: only `(x as T)` / `(x as? T)` with a simple T
			if j-2 > open && code[j-2].Kind == kotlin.Keyword && (code[j-2].Text == "as" || code[j-2].Text == "as?") &&
				code[j-1].Kind == kotlin.Ident {
				ty := Type{Name: strings.Trim(code[j-1].Text, "`"), Nullable: code[j-2].Text == "as?"}
				return TypeRef{Name: ty.Name, Full: ty}, open, true
			}
		}
		return TypeRef{}, -1, false
	case kotlin.Ident:
		if j > 0 && code[j-1].Kind == kotlin.At {
			return TypeRef{}, -1, false
		}
		return r.certainName(f, j, depth, false)
	}
	return TypeRef{}, -1, false
}

func endsOperand(t kotlin.Token) bool {
	switch t.Kind {
	case kotlin.Ident, kotlin.IntLit, kotlin.FloatLit, kotlin.CharLit, kotlin.StringEnd, kotlin.RParen, kotlin.RBracket, kotlin.RBrace:
		return true
	case kotlin.Keyword:
		return t.Text == "this" || t.Text == "true" || t.Text == "false" || t.Text == "null"
	}
	return false
}

// certainName: the type of the name at j, used as a value (call=false) or called (call=true).
func (r *Resolver) certainName(f *File, j int, depth int, call bool) (TypeRef, int, bool) {
	return r.certainNameSite(f, j, depth, call, nil)
}

// certainNameSite is certainName for a call whose argument list is described by site.
func (r *Resolver) certainNameSite(f *File, j int, depth int, call bool, site *callSite) (TypeRef, int, bool) {
	code := f.Code()
	start := j
	var recv Type
	var recvStatic *Target
	recvNullable := false
	if IsQualified(code, j) {
		if code[j-1].Text == "::" {
			return TypeRef{}, -1, false
		}
		rr, s, ok := r.certainFrom(f, j-2, depth+1)
		if !ok {
			return TypeRef{}, -1, false
		}
		start = s
		recv, recvStatic = rr.Full, rr.Static
		if recvStatic != nil {
			recv = Type{Name: recvStatic.Decl.Name}
		}
		if code[j-1].Text == "?." {
			recvNullable = recv.Nullable
			recv = recv.NonNull()
		}
	}
	var targets []Target
	for _, tg := range r.resolveIdentAt(f, j) {
		isFun := tg.Decl.Kind == kotlin.KindFunction || tg.Decl.Kind == kotlin.KindConstructor
		// `MaterialTheme.x` is the object, `MaterialTheme()` the function of the same name
		if !call && isFun || call && tg.Decl.Kind == kotlin.KindObject {
			continue
		}
		if call && site != nil && tg.Decl.Kind == kotlin.KindFunction && !arityOK(code, *site, tg.Decl) {
			continue // another overload fits the argument count
		}
		targets = append(targets, tg)
	}
	if len(targets) == 0 {
		return TypeRef{}, -1, false
	}
	var out TypeRef
	for i, tg := range targets {
		d := tg.Decl
		var tn string
		var static *Target
		switch {
		case d.Kind == kotlin.KindEnumEntry:
			if d.Parent == nil || call {
				return TypeRef{}, -1, false
			}
			tn = d.Parent.Name
		case IsClassLike(d):
			tn = d.Name
			if !call {
				tt := tg
				static = &tt
			}
		case d.Kind == kotlin.KindTypeAlias:
			return TypeRef{}, -1, false
		case d.Kind == kotlin.KindFunction || d.Kind == kotlin.KindConstructor:
			tn = r.TypeOf(tg)
			if d.Type == "" && d.Kind == kotlin.KindFunction && d.Initializer != "" && !r.certainBody(tg, depth) {
				return TypeRef{}, -1, false
			}
		default:
			if call || d.Delegated || d.HasModifier("vararg") {
				return TypeRef{}, -1, false
			}
			if d.Kind == kotlin.KindLambdaParam {
				lt := r.lambdaParamType(tg.File, d)
				if !lt.Known() {
					return TypeRef{}, -1, false
				}
				tn = lt.Name
				break
			}
			tn = r.TypeOf(tg)
			if d.Type == "" && !r.certainBody(tg, depth) {
				return TypeRef{}, -1, false
			}
		}
		full := r.targetFull(f, tg, call, recv, site, depth)
		if tn == "" && full.Known() {
			tn = full.Name // generic return type bound from the receiver / arguments
		}
		if tn == "" {
			return TypeRef{}, -1, false
		}
		if recvNullable && full.Name != "" {
			full.Nullable = true // `a?.b` on a nullable `a`
		}
		if i == 0 {
			out = TypeRef{Name: tn, Static: static, Full: full}
		} else if tn != out.Name || (static == nil) != (out.Static == nil) {
			return TypeRef{}, -1, false // overloads / several declarations disagree
		} else if full.String() != out.Full.String() {
			out.Full = Type{}
		}
	}
	return out, start, true
}

// certainBody reports whether the inferred type of a declaration's initializer is certain:
// the initializer must be a single postfix expression (no top-level binary operator such as
// `?:`) whose type is certain.
func (r *Resolver) certainBody(t Target, depth int) bool {
	_, ok := r.certainBodyRef(t, depth)
	return ok
}

// certainBodyRef is certainBody that also returns the initializer's type.
func (r *Resolver) certainBodyRef(t Target, depth int) (TypeRef, bool) {
	d := t.Decl
	if t.File == nil || d.BodyStart < 0 || d.BodyEnd <= d.BodyStart || strings.HasPrefix(d.Initializer, "for:") {
		return TypeRef{}, false
	}
	code := t.File.Code()
	k := t.File.CodeIndex(d.BodyEnd)
	if k > 0 && code[k].Start == d.BodyEnd && code[k-1].End == d.BodyEnd {
		k-- // a token (`;`, `)`) directly follows the body
	}
	if k < 0 || code[k].End != d.BodyEnd {
		return TypeRef{}, false
	}
	ref, start, ok := r.certainFrom(t.File, k, depth+1)
	if !ok || start < 0 {
		return TypeRef{}, false
	}
	// the expression must start the body (after `=` when the span includes it)
	first := start
	for first > 0 && code[first-1].Start >= d.BodyStart {
		first--
	}
	if first < start && !(first == start-1 && code[first].Kind == kotlin.Op && code[first].Text == "=") {
		return TypeRef{}, false
	}
	return ref, true
}

// UnresolvedMember reports whether the identifier at code index j (preceded by `.` or `?.`)
// certainly names no member or extension of its receiver.
func (r *Resolver) UnresolvedMember(f *File, j int) bool {
	code := f.Code()
	if j < 2 || code[j].Kind != kotlin.Ident {
		return false
	}
	if op := code[j-1]; op.Kind != kotlin.Op || (op.Text != "." && op.Text != "?.") {
		return false
	}
	name := strings.Trim(code[j].Text, "`")
	if name == "" || name == "class" || anyMembers[name] {
		return false
	}
	for k := j - 2; k >= 0 && code[k].Kind == kotlin.Ident; k -= 2 {
		// an import alias (or the root of a chain starting at one): members unknown
		for _, im := range f.AST.Imports {
			if im.Alias != "" && im.Alias == strings.Trim(code[k].Text, "`") {
				return false
			}
		}
		if k < 2 || code[k-1].Kind != kotlin.Op || (code[k-1].Text != "." && code[k-1].Text != "?.") {
			break
		}
	}
	ref, ok := r.certain(f, j-2, 0)
	if !ok || generatedName(name) {
		return false
	}
	types, static := []string{ref.Name}, ref.Static != nil
	// smart casts: a member of a type the value was checked against
	if code[j-2].Kind == kotlin.Ident {
		for _, st := range r.smartCastTypes(f, j-2) {
			if len(r.MemberLookup(f, TypeRef{Name: st}, name)) > 0 {
				return false
			}
			if _, ok := r.classCandidates(st); !ok {
				return false
			}
			types = append(types, st)
		}
	}
	for _, tn := range types {
		if generatedName(tn) {
			return false
		}
		cands, ok := r.classCandidates(tn)
		if !ok {
			return false
		}
		for _, c := range cands {
			if !r.complete(c, 0, map[*kotlin.Decl]bool{}) {
				return false
			}
			if r.hasMember(c, static || c.Decl.Kind == kotlin.KindObject, name) {
				return false
			}
			// Java statics and companions are reachable through the class name only
			if static {
				for _, ch := range c.Decl.Children {
					if ch.Name == name {
						return false
					}
				}
			}
		}
		if r.extensionMayApply(f, tn, static, name) {
			return false
		}
	}
	return true
}

// softNames are identifiers that are declared implicitly, plus soft keywords and modifiers
// (lexed as identifiers).
var softNames = func() map[string]bool {
	m := map[string]bool{}
	for _, w := range strings.Fields(`field it value args _ Companion
		by catch constructor delegate dynamic file finally get import init param property receiver set setparam where
		actual abstract annotation companion const crossinline data enum expect external final infix inline inner
		internal lateinit noinline open operator out override private protected public reified sealed suspend
		tailrec vararg context value`) {
		m[w] = true
	}
	return m
}()

// UnresolvedName reports whether the unqualified identifier at code index j names nothing
// declared anywhere (workspace, libraries, builtins). Requires a complete classpath.
func (r *Resolver) UnresolvedName(f *File, j int) bool {
	code := f.Code()
	t := code[j]
	if t.Kind != kotlin.Ident && t.Kind != kotlin.TemplateShort {
		return false
	}
	name := strings.Trim(strings.TrimLeft(t.Text, "$"), "`")
	if name == "" || softNames[name] || generatedName(name) || r.idx.hasName(name) {
		return false
	}
	if t.Kind == kotlin.Ident {
		if f.DeclAtName(t.Start) != nil || IsQualified(code, j) {
			return false
		}
		if j > 0 && code[j-1].Kind == kotlin.At || j+1 < len(code) && code[j+1].Kind == kotlin.At {
			return false // annotation use-site targets, labels
		}
		if j > 0 && code[j-1].Kind == kotlin.Op && code[j-1].Text == "::" {
			return false
		}
		if j+1 < len(code) && code[j+1].Kind == kotlin.Op && (code[j+1].Text == ":" || code[j+1].Text == "=") {
			return false // function-type parameter names, named arguments
		}
		if j+1 < len(code) && code[j+1].Kind == kotlin.Op && code[j+1].Text == "->" {
			return false // lambda parameters the parser did not model
		}
	}
	for _, im := range f.AST.Imports {
		if !im.Star && im.Name() == name {
			return false // introduced by an import (possibly under an alias)
		}
	}
	if len(r.Lookup(f, t.Start, name)) > 0 {
		return false
	}
	if t.Kind == kotlin.Ident && r.inReceiverLambda(f, j) {
		return false // may be a member of an implicit receiver we cannot see (builder DSLs)
	}
	return true
}

// inReceiverLambda reports whether code token j sits inside a lambda whose implicit receiver
// is not fully known (see lambdaReceivers): unqualified names there can be members of that
// receiver. Lambdas whose function type is known are modelled by Lookup instead.
func (r *Resolver) inReceiverLambda(f *File, j int) bool {
	_, unknown := r.lambdaReceivers(f, f.Code()[j].Start)
	return unknown
}

// ImportsResolved reports whether every import of f names something the index knows.
// When one does not, the classpath is incomplete for this file and unresolved-reference
// checks would be guesses.
func (r *Resolver) ImportsResolved(f *File) bool {
	for _, im := range f.AST.Imports {
		if im.Path == "" || !r.importResolved(im) {
			return false
		}
	}
	return true
}

func (r *Resolver) importResolved(im kotlin.Import) bool {
	path := im.Path
	if im.Star {
		if r.idx.hasPackage(path) {
			return true
		}
		name := path[strings.LastIndexByte(path, '.')+1:]
		for _, t := range r.idx.typesOf(name) {
			if r.QualifiedName(t) == path {
				return true
			}
		}
		return false
	}
	pkg, name := "", path
	if i := strings.LastIndexByte(path, '.'); i >= 0 {
		pkg, name = path[:i], path[i+1:]
	}
	if generatedName(name) {
		return true
	}
	if len(r.idx.topLevelOf(pkg, name)) > 0 {
		return true
	}
	for _, t := range r.idx.typesOf(name) {
		if r.QualifiedName(t) == path {
			return true
		}
	}
	// member of a class or object: a.b.Outer.member / a.b.Enum.ENTRY
	outer := pkg[strings.LastIndexByte(pkg, '.')+1:]
	for _, t := range r.idx.typesOf(outer) {
		if r.QualifiedName(t) == pkg && r.idx.hasName(name) {
			return true
		}
	}
	return false
}

// ImportResolvedPublic reports whether a single import names something the index knows.
func (r *Resolver) ImportResolvedPublic(im kotlin.Import) bool {
	return im.Path == "" || r.importResolved(im)
}
