package bridge

import "testing"

func TestDetectStates(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"login: ", StateLogin},
		{"Password: ", StatePassword},
		{"password:", StatePassword},
		{"密 码：", StatePassword},
		{"U-Boot 2024.01\r\n=> ", StateUboot},
		{"U-Boot>", StateUboot},
		{"hisilicon # ", StateUboot},
		{"BootROM - 1.0\r\n", StateUboot},
		{"root@host:~# ", StateShell},
		{"$ ", StateShell},
		{"~ #", StateShell},
		{"~ $", StateShell},
		{"sh-5.1# ", StateShell},
		{"hello world", StateUnknown},
		{"login: root\nPassword: ", StatePassword},
		{"Password: x\nlogin:", StateLogin},
		{"hisilicon # ", StateUboot},
	}
	for _, c := range cases {
		if got := Detect(true, []byte(c.in)); got != c.want {
			t.Fatalf("%q => %s want %s", c.in, got, c.want)
		}
	}
	if got := Detect(false, []byte("root@host:~# ")); got != StateDisconnected {
		t.Fatalf("disconnected=%s", got)
	}
	targets, ok := NormalizeTargets([]string{"login", "password", "login"})
	if !ok || len(targets) != 2 || !ContainsTarget(targets, "password") {
		t.Fatalf("targets=%v ok=%v", targets, ok)
	}
	if _, ok := NormalizeTargets([]string{}); ok {
		t.Fatal("empty targets should be invalid")
	}
	if _, ok := NormalizeTargets([]string{"bogus"}); ok {
		t.Fatal("bogus target should be invalid")
	}
}
