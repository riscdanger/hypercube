package hypercube

import (
	"strings"
	"testing"
)

func TestPolicyCubeFields(t *testing.T) {
	c, err := evalOperatorCube([]byte(`hyper9(
    pids = 128,
    cpus = 2,
    deny_read = [".env", "secrets/keys"],
    listen = True,
)`), nil)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := c.machine.ToPlan()
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"net enable\n",
		"pids 128\n",
		"cpus 2\n",
		"deny read ./.env\n",
		"deny read ./secrets/keys\n",
	} {
		if !strings.Contains(plan, want) {
			t.Errorf("the plan has no %q:\n%s", want, plan)
		}
	}
	if strings.Contains(plan, "netallow") {
		t.Errorf("a listen with no net names an allowlist:\n%s", plan)
	}
}

func TestOutboundAll(t *testing.T) {
	c, err := evalOperatorCube([]byte(`hyper9(net = ["*!*!*"])`), nil)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := c.machine.ToPlan()
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"net outbound\n", "netallow *!*!*\n"} {
		if !strings.Contains(plan, want) {
			t.Errorf("the plan has no %q:\n%s", want, plan)
		}
	}
}

func TestPolicyCubeFieldsRefuse(t *testing.T) {
	for _, tc := range []struct{ src, want string }{
		{`hyper9(pids = -1)`, "pids: -1 is negative"},
		{`hyper9(cpus = -1)`, "cpus: -1 is negative"},
		{`hyper9(deny_read = ["../outside"])`, "deny_read: \"../outside\" is no path within the project"},
		{`hyper9(listen = "yes")`, "listen: string is not a bool"},
	} {
		if _, err := evalOperatorCube([]byte(tc.src), nil); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v, want %q", tc.src, err, tc.want)
		}
	}
}
