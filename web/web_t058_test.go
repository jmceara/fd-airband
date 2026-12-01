package web

import (
	"regexp"
	"strings"
	"testing"
)

// A select whose options come from x-for shows its first option unless each option binds :selected (x-model runs before
// the options exist): the Opus output was shown as WAV. The channel pickers start on their static "All" option.
func TestSelectWithLoopedOptionsBindsSelected_RegressionT058(t *testing.T) {
	html := readAll(t)["index.html"]
	for _, sel := range regexp.MustCompile(`<select [^>]*x-model[^>]*>.*?</select>`).FindAllString(html, -1) {
		if !strings.Contains(sel, "<template x-for") || strings.Contains(sel, `x-model="channel"`) {
			continue
		}
		if !strings.Contains(sel, ":selected=") {
			t.Errorf("no :selected in %s", sel)
		}
	}
}

func TestActivityHasRefreshButton(t *testing.T) {
	if !strings.Contains(readAll(t)["index.html"], `id="actRefresh" style="align-self:flex-end" :disabled="busy" @click="reload(false)"`) {
		t.Error("the Activity tab has no Refresh button")
	}
}

// The SNR column of the log shows with Advanced off too.
func TestActivitySNRAlwaysShown_RegressionT058(t *testing.T) {
	html := readAll(t)["index.html"]
	for _, want := range []string{`<th>SNR</th>`, `<td class="num" x-text="r.snr"></td>`} {
		if !strings.Contains(html, want) {
			t.Errorf("the Activity table lacks %s", want)
		}
	}
}
