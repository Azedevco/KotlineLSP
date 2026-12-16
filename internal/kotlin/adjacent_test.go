package kotlin

import "testing"

func adjCount(src string) int {
	n := 0
	for _, e := range Parse(src, false).Errors {
		if e.Code == CodeAdjacentOperands {
			n++
		}
	}
	return n
}

func TestAdjacentOperandsPositive(t *testing.T) {
	for _, body := range []string{
		`println("Hello"2)`,
		`val x = "a" "b"`,
		`val x = 1 2`,
		`Text(x)s,`,
		`foo(a)b`,
		`val y = a[0]b`,
		`foo(bar(a)b)`,
		`foo(listOf(1)xs, 2)`,
		`val c = 'a' 'b'`,
		`foo("a"1)`,
	} {
		src := "fun f() {\n    " + body + "\n}\n"
		if adjCount(src) == 0 {
			t.Errorf("expected error: %s", body)
		}
	}
	if adjCount("fun f() {\n foo(a)b\n val x = 1 }") == 0 {
		t.Error("expected error before val")
	}
	if adjCount("fun f() { foo(\n  Text(x)s,\n) }") == 0 {
		t.Error("expected error in multi-line args")
	}
}

func TestAdjacentOperandsNegative(t *testing.T) {
	for _, body := range []string{
		`val x = a to b`,
		`if (x) y`,
		`if (x) y else z`,
		`while (c) i++`,
		`for (i in xs) f(i)`,
		`for (i in xs) i`,
		`do { i++ } while (c) `,
		`val a = foo() ?: bar`,
		`val a = list[0] to 1`,
		`val a = x(y) as T`,
		`val a = f() in s`,
		`val a = f() !in s`,
		`val a = f() is T`,
		`val a = f() by g`,
		`val a = x(y) shl 2`,
		`val a = when (x) { 1 -> "a"; else -> "b" }`,
		`when (x) { foo(1) -> a }`,
		"val a = \"a\"\n    val b = \"b\"",
		"val a = \"a\"\n    \"b\"",
		"val a = 1\n    2",
		"foo(x)\n    y",
		`val a = "${a}" + "b"`,
		`val a = "x${b("c")}y"`,
		`val a = """multi
line""" + "x"`,
		`try { } catch (e: E) { }`,
		`try { } catch (e: E) name`,
		`val a = x.map { it } `,
		"val a = foo(1) then\n        bar(2)",
		"val a = foo(1) then\n        \"x\"",
		`@Ann(1) val x = 1`,
		`@Ann(1) lateinit var x: Int`,
		`@Ann(1) foo`,
		`@field:Ann(1) foo`,
		`@kotlin.Ann(1) foo`,
		`val c = 'a'`,
		`outer@ for (i in xs) { break@outer }`,
		`foo(a) { it }`,
		`val a = foo(1) // comment`,
		`return foo(x)`,
		`if (a) return`,
		`val a = (b) -> c`,
		`foo(x) ; bar`,
		`val a: List<Int> = foo()`,
		`val x = f(a) where`,
		`val s = 1.5f`,
		`val s = 0x1F`,
		`val s = 1L`,
		`val s = 1..2`,
	} {
		src := "fun f() {\n    " + body + "\n}\n"
		if n := adjCount(src); n != 0 {
			t.Errorf("unexpected error (%d): %s", n, body)
		}
	}
	for _, src := range []string{
		"class A(val x: Int) name\n",
		"class A(val x: Int) : B(x)\n",
		"class A(val x: Int) where T : X\n",
		"class A(val x: Int) : B by c\n",
		"class A(val x: Int) { constructor(a: Int) : this(a) }\n",
		"class A { val x: Int get() = 1\n var y = 1\n  get() field\n  set(v) { field = v } }\n",
		"class A { init { foo() } }\n",
		"fun f(a: Int) name\n",
		"fun f(a: Int = 1) b\n",
		"fun <T> f(a: Int) where T : Any {}\n",
		"@Ann(1) class A\n",
		"@Ann(\"a\" \"b\") class A\n",
		"fun f(a: Int) = a\n",
		"enum class E(val x: Int) { A(1), B(2); }\n",
		"val f: (Int) -> Unit = {}\n",
		"typealias F = (Int) name\n",
		"fun f() { fun g(x: Int) h\n}\n",
		"fun main() {\n  val o = object : Foo(1) { override fun x() {} }\n}\n",
		"fun f() = x(y) infix z\n",
	} {
		if n := adjCount(src); n != 0 {
			t.Errorf("unexpected error (%d): %q", n, src)
		}
	}
}
