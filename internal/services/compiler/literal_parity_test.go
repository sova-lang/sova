package compiler

import "testing"

func TestOptionCollectionLiteralsMatchOnBothBackends(t *testing.T) {
	goOut, jsOut := compileAndRunBothBackends(t, `package app

type User {
    name: string = ""

    func toString(): string {
        return "U(" + this.name + ")"
    }
}

type Holder {
    items: []option<int> = [1, none]
}

func count(xs: []option<int>): int {
    return len(xs)
}

func give(): []option<int> {
    return [7, none]
}

func pair(): ([]option<int>, int) {
    return [8, none], 2
}

func main() {
    let s: []option<int> = [1, none, 3]
    println(s)
    let m: map<string, option<int> > = {"a": 1, "b": none}
    println(m)
    let n: [][]option<int> = [[1, none], [none, 2]]
    println(n)
    let u: []option<User> = [new User(name: "x"), none]
    println(u)
    println(count([1, none, 2]))
    println(give())
    let h = new Holder()
    h.items = [4, none]
    println(h.items)
    let a, b = pair()
    println(a)
    println(b)
    let t: ([]option<int>, int) = ([5, none], 1)
    println(t)
    let f: []option<float> = [1, none, 2.5]
    println(f)
}
`)

	want := "[1 <nil> 3]\nmap[a:1 b:<nil>]\n[[1 <nil>] [<nil> 2]]\n[U(x) <nil>]\n3\n[7 <nil>]\n[4 <nil>]\n[8 <nil>]\n2\n[[5 <nil>] 1]\n[1 <nil> 2.5]\n"
	if jsOut != want {
		t.Errorf("unexpected js output\nwant: %q\ngot:  %q", want, jsOut)
	}

	if goOut != want {
		t.Errorf("unexpected go output\nwant: %q\ngot:  %q", want, goOut)
	}
}

func TestFloatConstantArithmeticMatchesOnBothBackends(t *testing.T) {
	goOut, jsOut := compileAndRunBothBackends(t, `package app

const SUM = 0.1 + 0.2
const TENTH = 0.1

func main() {
    println(0.1 + 0.2)
    println(0.1 + 0.2 == 0.3)
    println(0.3 - 0.1)
    println(1.1 * 1.1)
    println(0.7 / 0.1)
    println((0.1) + (0.2))
    println(-0.1 - 0.2)
    println(3 * 0.1)
    let i = 3
    println(i * 0.1)
    println(i + 0.1 + 0.2)
    println(SUM)
    println(SUM == 0.3)
    println(TENTH + 0.2)
    println(0.1 + 0.2 > 0.3)
    println(7 / 2)
    println(3.7 as int)
}
`)

	want := "0.30000000000000004\nfalse\n0.19999999999999998\n1.2100000000000002\n6.999999999999999\n" +
		"0.30000000000000004\n-0.30000000000000004\n0.30000000000000004\n0.30000000000000004\n3.3000000000000003\n" +
		"0.30000000000000004\nfalse\n0.30000000000000004\ntrue\n3\n3\n"

	if jsOut != want {
		t.Errorf("unexpected js output\nwant: %q\ngot:  %q", want, jsOut)
	}

	if goOut != want {
		t.Errorf("unexpected go output\nwant: %q\ngot:  %q", want, goOut)
	}
}
