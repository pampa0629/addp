package service

import (
	"context"
	"errors"
	"log"
	"time"

	"github.com/addp/monitor/internal/metricsdiscovery"
	"github.com/addp/monitor/internal/models"
	"github.com/addp/monitor/internal/repository"
	"github.com/addp/monitor/internal/resourcequery"
	"gorm.io/gorm"
)

const (
	collectionJob      = "addp_nodes"
	collectionTrigger  = 90 * time.Second
	collectionRecovery = 30 * time.Second
)

var collectionSignals = [...]string{"discovery_failed", "target_samples_missing", "scrape_timeout", "scrape_failed", "target_excluded"}

type collectionWindow struct {
	since     time.Time
	risk      bool
	committed bool
}

type collectionState struct {
	previous                        resourcequery.CollectionPulse
	policy                          uint64
	lastRefresh                     time.Time
	discoveryKnown, discoveryFailed bool
	windows                         [len(collectionSignals)]collectionWindow
	admission                       metricsdiscovery.AdmissionSummary
}

// A new leader starts with empty windows. Only an explicit observation can
// close an incident carried over from an earlier tenure.
func (s *collectionState) observe(p resourcequery.CollectionPulse, version uint64) []PlatformAlertEvaluation {
	old := s.previous
	dt := p.SampledAt.Sub(old.SampledAt)
	refreshes, failures := p.Refreshes-old.Refreshes, p.Failures-old.Failures
	if old.SampledAt.IsZero() || s.policy != version || dt <= 0 || dt > 16*time.Second || refreshes < 0 || refreshes > 1 || failures < 0 || failures > refreshes {
		*s = collectionState{previous: p, policy: version}
		return nil
	}
	s.previous = p
	if !s.lastRefresh.IsZero() && p.SampledAt.Sub(s.lastRefresh) > 45*time.Second {
		s.discoveryKnown = false
		s.windows = [len(collectionSignals)]collectionWindow{}
	}
	if refreshes == 1 {
		s.lastRefresh = p.SampledAt
		s.discoveryKnown = true
		s.discoveryFailed = failures == 1
	}
	var result []PlatformAlertEvaluation
	for i, signal := range collectionSignals {
		w := &s.windows[i]
		if !s.discoveryKnown || (signal != "discovery_failed" && s.discoveryFailed) {
			*w = collectionWindow{}
			continue
		}
		var risk bool
		switch signal {
		case "discovery_failed":
			if refreshes == 0 {
				continue
			}
			risk = s.discoveryFailed
		case "target_excluded":
			if refreshes == 0 {
				continue
			}
			// No extra probes. If another replica handled discovery, wait
			// for fresh local evidence instead of inferring a rejection.
			age := p.SampledAt.Sub(s.admission.At)
			if age < 0 || age > 16*time.Second || s.admission.Candidates == 0 || s.admission.Admitted != p.Discovered {
				*w = collectionWindow{}
				continue
			}
			risk = s.admission.Admitted < s.admission.Candidates
		default:
			switch signal {
			case "target_samples_missing":
				risk = p.Online+p.Failed < p.Discovered
			case "scrape_timeout":
				risk = p.TimedOut > 0
			case "scrape_failed":
				risk = p.Failed > p.TimedOut
			}
			// A different failure or an empty target set cannot prove recovery.
			if p.Discovered == 0 || (!risk && p.Online != p.Discovered) {
				*w = collectionWindow{}
				continue
			}
		}
		if w.since.IsZero() || w.risk != risk {
			*w = collectionWindow{since: p.SampledAt, risk: risk}
			continue
		}
		verdict, hold := PlatformAlertNormal, collectionRecovery
		if risk {
			verdict, hold = PlatformAlertRisk, collectionTrigger
		}
		if p.SampledAt.Sub(w.since) < hold || (!risk && w.committed) {
			continue
		}
		result = append(result, PlatformAlertEvaluation{
			Category: models.PlatformAlertCategoryCollection, SubjectKind: models.PlatformAlertSubjectCollection, SubjectID: collectionJob,
			Signal: signal, Severity: "warning", Verdict: verdict,
		})
		w.committed = true
	}
	return result
}

type CollectionEvaluator struct {
	Targets      *MonitoringTargetService
	Observations *ResourceObservationService
	Source       *resourcequery.Client
	Alerts       *PlatformAlertService
	writer       *evaluationWriter
}

func (e CollectionEvaluator) Run(ctx context.Context) {
	if e.Source == nil || e.Observations == nil || !e.Observations.enabled || e.Targets == nil || e.Alerts == nil {
		return
	}
	var state collectionState
	unavailable := false
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()
	for ctx.Err() == nil {
		if err := e.evaluate(ctx, &state); err != nil {
			state = collectionState{}
			if !unavailable && ctx.Err() == nil {
				log.Print("Monitor collection health evaluation unavailable")
			}
			unavailable = true
		} else if unavailable {
			unavailable = false
			log.Print("Monitor collection health evaluation available")
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (e CollectionEvaluator) evaluate(ctx context.Context, state *collectionState) error {
	var p resourcequery.CollectionPulse
	var version uint64
	err := e.Observations.readCollection(ctx, "monitor.collection_health", func(ctx context.Context, at time.Time, cfg ResourceQueryPolicyResponse) error {
		version = cfg.Version
		var err error
		p, err = e.Source.CollectionPulse(ctx, at, cfg.Budget)
		return err
	})
	if err != nil {
		return err
	}
	state.admission = e.Targets.projector.LastAdmission()
	changes := state.observe(p, version)
	if len(changes) == 0 {
		return nil
	}
	return e.writer.transaction(ctx, e.Alerts.db, func(tx *gorm.DB) error {
		if err := repository.LockResourceQueryPolicy(tx); err != nil {
			return err
		}
		var current models.ResourceQueryPolicy
		if err := tx.First(&current, 1).Error; err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		now := time.Now().UTC()
		if current.Version != version || now.Sub(p.SampledAt) > 16*time.Second {
			return resourcequery.ErrUnavailable
		}
		for _, change := range changes {
			if err := reconcilePlatformAlert(tx, e.Alerts, change, now); err != nil {
				return err
			}
		}
		return nil
	})
}
