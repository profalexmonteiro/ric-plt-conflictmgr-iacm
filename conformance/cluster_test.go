package conformance

import (
	"os"
	"os/exec"
	"testing"
)

// SRCS SEC-CTL-NEAR-RT-3C / WP7 item 4: no cluster, um xApp não alcança a
// porta RMR do E2 Termination (nem pelo Service nem pelo IP do pod) e o CM
// alcança. Depende do cluster: só roda com IACM_CLUSTER_CHECK=1.
func TestSRCS_SEC_CTL_NEAR_RT_3C_NoDirectRMRPath(t *testing.T) {
	if os.Getenv("IACM_CLUSTER_CHECK") != "1" {
		t.Skip("verificação de cluster: defina IACM_CLUSTER_CHECK=1")
	}
	out, err := exec.Command("bash", "e2term-path-check.sh").CombinedOutput()
	t.Logf("%s", out)
	if err != nil {
		t.Fatalf("caminho direto xApp -> e2term aberto ou CM sem acesso: %v", err)
	}
}
