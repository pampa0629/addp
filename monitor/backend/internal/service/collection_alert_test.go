package service

import (
	"strings"
	"testing"
	"time"

	"github.com/addp/monitor/internal/metricsdiscovery"
	"github.com/addp/monitor/internal/models"
	"github.com/addp/monitor/internal/resourcequery"
)

func pulseAt(step int) resourcequery.CollectionPulse {
	return resourcequery.CollectionPulse{SampledAt: time.Unix(1800000000+int64(step)*15, 0), Refreshes: int64(step / 2), Discovered: 3, Online: 3}
}

func TestCollectionAlertWindows(t *testing.T) {
	for _, signal := range collectionSignals {
		t.Run(signal, func(t *testing.T) {
			var state collectionState
			opened, closed := 0, 0
			for i := 0; i <= 14; i++ {
				p := pulseAt(i)
				state.admission = metricsdiscovery.AdmissionSummary{At: p.SampledAt, Candidates: 3, Admitted: 3}
				if i <= 9 {
					p.Online--
					switch signal {
					case "target_excluded":
						p.Online = 3
						state.admission.Candidates = 4
					case "discovery_failed":
						p.Failures = p.Refreshes
						p.Failed = 1
					case "scrape_failed":
						p.Failed = 1
					case "scrape_timeout":
						p.Failed = 1
						p.TimedOut = 1
					}
				} else if signal == "discovery_failed" {
					p.Failures = 4
				}
				for _, e := range state.observe(p, 1) {
					if !e.valid() {
						t.Fatal(e)
					}
					if e.Verdict == PlatformAlertRisk {
						if i < 8 || e.Signal != signal {
							t.Fatalf("unexpected risk at %d: %+v", i, e)
						}
						if opened == 0 {
							opened = i
						}
					} else if e.Signal == signal {
						if closed != 0 {
							t.Fatal("repeated normal write")
						}
						closed = i
					}
				}
			}
			if opened != 8 || closed != 12 {
				t.Fatalf("open %d resolve %d", opened, closed)
			}
		})
	}
}

func TestCollectionAlertBreaksAndUnknown(t *testing.T) {
	for _, scenario := range []string{"duplicate", "skip", "reset", "tenure", "policy", "short", "stalled", "empty", "missing"} {
		t.Run(scenario, func(t *testing.T) {
			var state collectionState
			for i := 0; i <= 11; i++ {
				p := pulseAt(i)
				p.Online = 2
				p.Failed = 1
				p.TimedOut = 1
				version := uint64(1)
				if i >= 7 {
					switch scenario {
					case "duplicate":
						p = pulseAt(6)
						p.Online = 2
						p.Failed = 1
						p.TimedOut = 1
					case "skip":
						p.SampledAt = p.SampledAt.Add(15 * time.Second)
					case "reset":
						p.Refreshes -= 3
					case "tenure":
						if i == 7 {
							state = collectionState{}
						}
					case "policy":
						version = 2
					case "short":
						p.Online = 3
						p.Failed = 0
						p.TimedOut = 0
					case "empty":
						p.Discovered = 0
						p.Online = 0
						p.Failed = 0
						p.TimedOut = 0
					case "missing":
						p.Failed = 0
						p.TimedOut = 0
					}
				}
				if scenario == "stalled" && i >= 3 {
					p.Refreshes = 1
				}
				for _, e := range state.observe(p, version) {
					if e.Verdict == PlatformAlertRisk || (e.Signal == "scrape_timeout" && scenario != "short") {
						t.Fatalf("spurious event at %d: %+v", i, e)
					}
				}
			}
		})
	}
}

func TestCollectionAlertRejectsUnknownIdentityAndStaleAdmission(t *testing.T) {
	var state collectionState
	for step := 0; step < 15; step++ {
		p := pulseAt(step)
		state.admission = metricsdiscovery.AdmissionSummary{At: p.SampledAt.Add(-20 * time.Second), Candidates: 4, Admitted: 3}
		for _, e := range state.observe(p, 2) {
			if e.Signal == "target_excluded" {
				t.Fatal("used stale admission")
			}
			if !e.valid() {
				t.Fatal(e)
			}
			e.SubjectID = "another_job"
			if e.valid() {
				t.Fatal("wrong job")
			}
			e.SubjectID = collectionJob
			e.Signal = "unknown"
			if e.valid() {
				t.Fatal("unknown signal")
			}
		}
	}
	for _, signal := range collectionSignals {
		for _, lang := range []string{"zh-CN", "en"} {
			name := platformAlertName(models.PlatformAlertIncident{Category: models.PlatformAlertCategoryCollection, Signal: signal}, lang)
			if name == "" || strings.Contains(name, "monitor.platform_alert.name.") {
				t.Fatalf("untranslated %s %s %q", signal, lang, name)
			}
			if signal == "scrape_timeout" && lang == "zh-CN" && name != "指标抓取持续超时" {
				t.Fatal(name)
			}
		}
	}
}
