package srcdir

import "testing"

func TestHello(t *testing.T) {
	if Hello() != "hi" {
		t.Fatal("夹具坏了")
	}
}
