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
