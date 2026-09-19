package metrics

import (
	"fmt"
	"sort"
)

// Domain groups the declared families by the part of the application they
// describe.
type Domain string

const (
	DomainHTTP     Domain = "http"
	DomainBusiness Domain = "business"
	DomainCache    Domain = "cache"
	DomainDatabase Domain = "database"
	DomainJobs     Domain = "jobs"
	DomainEmail    Domain = "email"
	DomainSecurity Domain = "security"
)

// Type is the Prometheus metric type a family is declared with.
type Type string

const (
	TypeCounter   Type = "counter"
	TypeGauge     Type = "gauge"
	TypeHistogram Type = "histogram"
)

// Family declares one metric family: the name it is exposed under, its help
// text, its type, its label names and the domain it belongs to.
type Family struct {
	Name   string
	Help   string
	Type   Type
	Domain Domain
	Labels []string
}

// Catalog is the declared metric surface of an application: the families that
// its /metrics endpoint is expected to expose. It is built from a slice the
// caller owns — there is no package-level catalog — and every family is
// validated, so a malformed or duplicated declaration fails where it is written
// instead of at scrape time.
type Catalog struct {
	families []Family
	byName   map[string]Family
}

// NewCatalog validates families and returns the catalog of them.
func NewCatalog(families []Family) (*Catalog, error) {
	catalog := &Catalog{
		families: make([]Family, 0, len(families)),
		byName:   make(map[string]Family, len(families)),
	}
	for _, family := range families {
		if err := validateFamily(family); err != nil {
			return nil, err
		}
		if _, exists := catalog.byName[family.Name]; exists {
			return nil, fmt.Errorf("metrics: family %q is declared twice", family.Name)
		}
		catalog.families = append(catalog.families, family)
		catalog.byName[family.Name] = family
	}
	return catalog, nil
}

func validateFamily(family Family) error {
	if !validMetricName(family.Name) {
		return fmt.Errorf("metrics: %q is not a valid metric name", family.Name)
	}
	if family.Help == "" {
		return fmt.Errorf("metrics: family %q has no help text", family.Name)
	}
	switch family.Type {
	case TypeCounter, TypeGauge, TypeHistogram:
	default:
		return fmt.Errorf("metrics: family %q declares unknown type %q", family.Name, family.Type)
	}
	switch family.Domain {
	case DomainHTTP, DomainBusiness, DomainCache, DomainDatabase, DomainJobs, DomainEmail, DomainSecurity:
	default:
		return fmt.Errorf("metrics: family %q declares unknown domain %q", family.Name, family.Domain)
	}
	seen := make(map[string]bool, len(family.Labels))
	for _, label := range family.Labels {
		if !validMetricName(label) {
			return fmt.Errorf("metrics: family %q declares invalid label %q", family.Name, label)
		}
		if seen[label] {
			return fmt.Errorf("metrics: family %q declares label %q twice", family.Name, label)
		}
		seen[label] = true
	}
	return nil
}

// validMetricName reports whether name is a Prometheus-style metric or label
// name: lower case letters, digits and underscores.
func validMetricName(name string) bool {
	if name == "" {
		return false
	}
	for _, r := range name {
		if (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '_' {
			return false
		}
	}
	return true
}

// Families returns the declared families, in declaration order.
func (c *Catalog) Families() []Family {
	return append([]Family(nil), c.families...)
}

// Names returns the declared metric names, sorted.
func (c *Catalog) Names() []string {
	names := make([]string, 0, len(c.families))
	for _, family := range c.families {
		names = append(names, family.Name)
	}
	sort.Strings(names)
	return names
}

// Family returns the declaration of one family.
func (c *Catalog) Family(name string) (Family, bool) {
	family, ok := c.byName[name]
	return family, ok
}

// Domain returns the declared families of one domain, in declaration order.
func (c *Catalog) Domain(domain Domain) []Family {
	var families []Family
	for _, family := range c.families {
		if family.Domain == domain {
			families = append(families, family)
		}
	}
	return families
}

// BlueprintFamilies returns the catalog a Blueprint application exposes: the
// HTTP, business, scheduler and database families the shell creates. Families a
// Collector materializes declare themselves through Collector.Families and are
// appended by the caller; passing both to NewCatalog together is what catches a
// family declared in two places.
func BlueprintFamilies() []Family {
	return []Family{
		{
			Name:   "blueprint_http_requests_total",
			Help:   "Total HTTP requests",
			Type:   TypeCounter,
			Domain: DomainHTTP,
			Labels: []string{"method", "path", "status"},
		},
		{
			Name:   "blueprint_http_request_duration_seconds",
			Help:   "HTTP request duration",
			Type:   TypeHistogram,
			Domain: DomainHTTP,
			Labels: []string{"method", "path"},
		},
		{
			Name:   "blueprint_auth_logins_total",
			Help:   "Total login attempts",
			Type:   TypeCounter,
			Domain: DomainSecurity,
			Labels: []string{"status"},
		},
		{
			Name:   "blueprint_auth_registrations_total",
			Help:   "Total registrations",
			Type:   TypeCounter,
			Domain: DomainBusiness,
		},
		{
			Name:   "blueprint_orders_total",
			Help:   "Total orders created",
			Type:   TypeCounter,
			Domain: DomainBusiness,
			Labels: []string{"status", "payment_method"},
		},
		{
			Name:   "blueprint_orders_revenue_total",
			Help:   "Total revenue in cents",
			Type:   TypeCounter,
			Domain: DomainBusiness,
			Labels: []string{"payment_method"},
		},
		{
			Name:   "blueprint_users_total",
			Help:   "Total registered users",
			Type:   TypeGauge,
			Domain: DomainBusiness,
		},
		{
			Name:   "blueprint_products_total",
			Help:   "Total active products",
			Type:   TypeGauge,
			Domain: DomainBusiness,
		},
		{
			Name:   "blueprint_blog_posts_total",
			Help:   "Total blog posts",
			Type:   TypeGauge,
			Domain: DomainBusiness,
		},
		{
			Name:   "blueprint_waitlist_total",
			Help:   "Total waitlist entries",
			Type:   TypeGauge,
			Domain: DomainBusiness,
		},
		{
			Name:   "blueprint_rate_limit_hits_total",
			Help:   "Rate limit hits (429 responses)",
			Type:   TypeCounter,
			Domain: DomainSecurity,
			Labels: []string{"key_type"},
		},
		{
			Name:   "blueprint_errors_total",
			Help:   "Total application errors",
			Type:   TypeCounter,
			Domain: DomainSecurity,
			Labels: []string{"source"},
		},
		{
			Name:   "blueprint_cron_job_runs_total",
			Help:   "Total cron job executions by handler and outcome",
			Type:   TypeCounter,
			Domain: DomainJobs,
			Labels: []string{"handler", "status"},
		},
		{
			Name:   "blueprint_cron_job_duration_seconds",
			Help:   "Cron job execution duration",
			Type:   TypeHistogram,
			Domain: DomainJobs,
			Labels: []string{"handler"},
		},
		{
			Name:   "blueprint_matview_refresh_total",
			Help:   "Materialized view refresh attempts by view and outcome",
			Type:   TypeCounter,
			Domain: DomainDatabase,
			Labels: []string{"view", "status"},
		},
		{
			Name:   "blueprint_matview_refresh_duration_seconds",
			Help:   "Materialized view refresh duration",
			Type:   TypeHistogram,
			Domain: DomainDatabase,
			Labels: []string{"view"},
		},
		{
			Name:   "blueprint_matview_last_success_timestamp_seconds",
			Help:   "Unix timestamp of the last successful refresh per materialized view",
			Type:   TypeGauge,
			Domain: DomainDatabase,
			Labels: []string{"view"},
		},
	}
}
