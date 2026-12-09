package compiler

import (
	"strings"
	"testing"
)

func TestGenericTypeMemberResultsAreAssertedInGo(t *testing.T) {
	goSrc := compileBackendWithoutWires(t, `package app on backend

type Box<T> {
    value: T
    items: []T
    opt: option<T>
    func get(): T { return this.value }
}

func main() {
    let b = new Box<int>(value: 3, items: [1, 2], opt: 4)
    b.value = 5
    b.value += 1
    println(b.get() + b.value + (b.opt ?? 0))
    for x in b.items {
        println(x + 1)
    }
}
`)

	for _, want := range []string{".get().(int64)", ".Value.(int64)", "__out[__i] = __v.(int64)", "Value = int64(5)", "Value = (int64)("} {
		if !strings.Contains(goSrc, want) {
			t.Fatalf("emitted Go missing %q\n--- output.go ---\n%s", want, goSrc)
		}
	}
}
