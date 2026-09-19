package metrics

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/prometheus/client_golang/prometheus"
)

// Sample is one value of a derived gauge: the label values the family declares,
// in order, and the value that was read for them.
type Sample struct {
	Labels []string
	Value  float64
}

// ReadFunc reads the current samples of a derived gauge — a count from SQL, a
// size from Redis, a pool statistic. It is called by Refresh, never by a scrape.
type ReadFunc func(ctx context.Context) ([]Sample, error)

// Gauge declares one derived gauge: the family it is exposed as, the label names
// that family carries, and how to read its current values.
type Gauge struct {
	Name   string
	Help   string
	Domain Domain
	Labels []string
	Read   ReadFunc
}

// Family returns the declaration of the gauge as a metric family.
func (g Gauge) Family() Family {
	domain := g.Domain
	if domain == "" {
		domain = DomainBusiness
	}
	return Family{Name: g.Name, Help: g.Help, Type: TypeGauge, Domain: domain, Labels: g.Labels}
}

// CollectorConfig is the explicit configuration of a Collector.
type CollectorConfig struct {
	// Gauges are the derived gauges this collector materializes.
	Gauges []Gauge
	// Timeout bounds one read. Zero uses DefaultReadTimeout.
	Timeout time.Duration
	// OnError is called for every gauge whose read failed, for the caller's
	// logging. A nil hook only silences that log line.
	OnError func(name string, err error)
	// Registerer is where the collector registers itself. A nil registerer keeps
	// the collector detached, which is what a test wants.
	Registerer prometheus.Registerer
}

// DefaultReadTimeout bounds one gauge read when the configuration does not.
const DefaultReadTimeout = 5 * time.Second

// Collector materializes gauges whose value is not known to the process: it
// reads them on demand — from a periodic job — and exposes the last value that
// was read. A read that fails leaves the previous value in place and is
// reported, so a scrape never sees a gauge flap to zero because a query broke.
type Collector struct {
	gauges []*trackedGauge
	cfg    CollectorConfig
	mu     sync.Mutex // serializes Refresh
}

// trackedGauge is one declared gauge plus its live metric.
type trackedGauge struct {
	gauge  Gauge
	metric *prometheus.GaugeVec
}

// NewCollector validates the declared gauges and builds the metrics behind them.
func NewCollector(cfg CollectorConfig) (*Collector, error) {
	if cfg.Timeout <= 0 {
		cfg.Timeout = DefaultReadTimeout
	}
	collector := &Collector{cfg: cfg, gauges: make([]*trackedGauge, 0, len(cfg.Gauges))}
	seen := make(map[string]bool, len(cfg.Gauges))
	for _, gauge := range cfg.Gauges {
		family := gauge.Family()
		if err := validateFamily(family); err != nil {
			return nil, err
		}
		if seen[family.Name] {
			return nil, fmt.Errorf("metrics: gauge %q is declared twice", family.Name)
		}
		if gauge.Read == nil {
			return nil, fmt.Errorf("metrics: gauge %q has no read function", family.Name)
		}
		seen[family.Name] = true
		collector.gauges = append(collector.gauges, &trackedGauge{
			gauge: gauge,
			metric: prometheus.NewGaugeVec(prometheus.GaugeOpts{
				Name: family.Name,
				Help: family.Help,
			}, family.Labels),
		})
	}
	if cfg.Registerer != nil {
		if err := cfg.Registerer.Register(collector); err != nil {
			return nil, fmt.Errorf("metrics: register collector: %w", err)
		}
	}
	return collector, nil
}

// Families returns the declarations of the gauges this collector materializes,
// so a caller can validate them against its catalog.
func (c *Collector) Families() []Family {
	families := make([]Family, 0, len(c.gauges))
	for _, tracked := range c.gauges {
		families = append(families, tracked.gauge.Family())
	}
	return families
}

// Describe implements prometheus.Collector.
func (c *Collector) Describe(ch chan<- *prometheus.Desc) {
	for _, tracked := range c.gauges {
		tracked.metric.Describe(ch)
	}
}

// Collect implements prometheus.Collector: a scrape reads the values Refresh
// last stored, and never talks to the database itself.
func (c *Collector) Collect(ch chan<- prometheus.Metric) {
	for _, tracked := range c.gauges {
		tracked.metric.Collect(ch)
	}
}

// GaugeResult is the outcome of reading one gauge.
type GaugeResult struct {
	Family   Family
	Samples  int
	Value    float64
	Duration time.Duration
	Err      error
}

// RefreshReport is what one Refresh did, gauge by gauge. It is the payload the
// periodic job returns, so a failed read is visible in the job history and not
// only in the process log.
type RefreshReport struct {
	Started  time.Time
	Finished time.Time
	Gauges   []GaugeResult
}

// gaugeRecord is the wire shape of a GaugeResult: a gauge is identified by name
// there, and a failure by its message.
type gaugeRecord struct {
	Name       string  `json:"name"`
	Samples    int     `json:"samples"`
	Value      float64 `json:"value,omitempty"`
	DurationMs int64   `json:"duration_ms"`
	Error      string  `json:"error,omitempty"`
}

// MarshalJSON renders the result for a job record or a log line. The error
// becomes its message: an error value does not survive a JSON round trip.
func (r GaugeResult) MarshalJSON() ([]byte, error) {
	record := gaugeRecord{
		Name:       r.Family.Name,
		Samples:    r.Samples,
		Value:      r.Value,
		DurationMs: r.Duration.Milliseconds(),
	}
	if r.Err != nil {
		record.Error = r.Err.Error()
	}
	return json.Marshal(record)
}

// UnmarshalJSON reads back what MarshalJSON wrote, so the report a job stored in
// its execution record can be decoded again.
func (r *GaugeResult) UnmarshalJSON(data []byte) error {
	var record gaugeRecord
	if err := json.Unmarshal(data, &record); err != nil {
		return err
	}
	r.Family = Family{Name: record.Name, Type: TypeGauge}
	r.Samples = record.Samples
	r.Value = record.Value
	r.Duration = time.Duration(record.DurationMs) * time.Millisecond
	if record.Error != "" {
		r.Err = errors.New(record.Error)
	}
	return nil
}

// Failed returns how many gauges could not be read.
func (r RefreshReport) Failed() int {
	failed := 0
	for _, result := range r.Gauges {
		if result.Err != nil {
			failed++
		}
	}
	return failed
}

// Refresh reads every gauge and stores the values, in parallel, each bounded by
// the configured timeout. Gauges are independent: one failing read neither
// aborts the others nor clears the value it last stored.
func (c *Collector) Refresh(ctx context.Context) RefreshReport {
	c.mu.Lock()
	defer c.mu.Unlock()

	report := RefreshReport{Started: time.Now(), Gauges: make([]GaugeResult, len(c.gauges))}
	var wg sync.WaitGroup
	for i, tracked := range c.gauges {
		wg.Add(1)
		go func(i int, tracked *trackedGauge) {
			defer wg.Done()
			report.Gauges[i] = c.read(ctx, tracked)
		}(i, tracked)
	}
	wg.Wait()
	report.Finished = time.Now()
	return report
}

// read runs one gauge's read function and stores what it returned.
func (c *Collector) read(ctx context.Context, tracked *trackedGauge) GaugeResult {
	result := GaugeResult{Family: tracked.gauge.Family()}
	startedAt := time.Now()

	readCtx, cancel := context.WithTimeout(ctx, c.cfg.Timeout)
	defer cancel()

	samples, err := tracked.gauge.Read(readCtx)
	result.Duration = time.Since(startedAt)
	if err != nil {
		result.Err = err
		c.reportError(tracked.gauge.Name, err)
		return result
	}

	for _, sample := range samples {
		if len(sample.Labels) != len(tracked.gauge.Labels) {
			result.Err = fmt.Errorf("gauge %q declares %d labels, sample has %d",
				tracked.gauge.Name, len(tracked.gauge.Labels), len(sample.Labels))
			c.reportError(tracked.gauge.Name, result.Err)
			return result
		}
		tracked.metric.WithLabelValues(sample.Labels...).Set(sample.Value)
	}
	result.Samples = len(samples)
	if len(samples) == 1 {
		result.Value = samples[0].Value
	}
	return result
}

func (c *Collector) reportError(name string, err error) {
	if c.cfg.OnError != nil {
		c.cfg.OnError(name, err)
	}
}
