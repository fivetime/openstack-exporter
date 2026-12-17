package exporters

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/url"
	"strconv"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/pagination"
	"github.com/prometheus/client_golang/prometheus"
)

// The statuses of a Zun container (zun/common/consts.py CONTAINER_STATUSES).
var knownZunContainerStatuses = map[string]int{
	"Creating":   0,
	"Created":    1,
	"Running":    2,
	"Stopped":    3,
	"Paused":     4,
	"Restarting": 5,
	"Rebuilding": 6,
	"Deleting":   7,
	"Deleted":    8,
	"Dead":       9,
	"Unknown":    10,
	"Error":      11,
}

// The statuses of a Zun capsule (zun/common/consts.py CAPSULE_STATUSES).
var knownZunCapsuleStatuses = map[string]int{
	"Pending":   0,
	"Running":   1,
	"Succeeded": 2,
	"Failed":    3,
	"Unknown":   4,
}

func mapZunContainerStatus(current string) int {
	return mapStatus(knownZunContainerStatuses, current)
}

func mapZunCapsuleStatus(current string) int {
	return mapStatus(knownZunCapsuleStatuses, current)
}

type ZunExporter struct {
	BaseOpenStackExporter
}

// zunService is an entry of GET /v1/services. state is "up" or "down", as
// zun-api judges it from the last report of the service.
type zunService struct {
	ID               int    `json:"id"`
	Host             string `json:"host"`
	Binary           string `json:"binary"`
	State            string `json:"state"`
	Disabled         bool   `json:"disabled"`
	ForcedDown       bool   `json:"forced_down"`
	AvailabilityZone string `json:"availability_zone"`
}

// zunContainer is an entry of GET /v1/containers or /v1/capsules. host is
// only shown to whom the policy container:get_one:host (capsule:get_one:host)
// allows, admin by default; without it the field is empty.
type zunContainer struct {
	UUID      string `json:"uuid"`
	Name      string `json:"name"`
	ProjectID string `json:"project_id"`
	Host      string `json:"host"`
	Status    string `json:"status"`
	TaskState string `json:"task_state"`
}

// zunPage is a page of a Zun list. Zun links the next page as "next" (null
// on the last page). The link is built from the request as zun-api saw it,
// behind a proxy maybe not an address the exporter can reach, so only its
// query is trusted: the next page is asked for at the URL the first was.
type zunPage struct {
	pagination.LinkedPageBase
	listURL string
	key     string
}

func (page zunPage) NextPageURL() (string, error) {
	var s struct {
		Next *string `json:"next"`
	}
	if err := page.ExtractInto(&s); err != nil {
		return "", err
	}
	if s.Next == nil || *s.Next == "" {
		return "", nil
	}
	nextURL, err := url.Parse(*s.Next)
	if err != nil {
		return "", err
	}
	listURL, err := url.Parse(page.listURL)
	if err != nil {
		return "", err
	}
	q := listURL.Query()
	for k, v := range nextURL.Query() {
		q[k] = v
	}
	listURL.RawQuery = q.Encode()
	return listURL.String(), nil
}

func (page zunPage) IsEmpty() (bool, error) {
	if page.StatusCode == 204 {
		return true, nil
	}
	items, err := extractZunContainers(page)
	return len(items) == 0, err
}

func extractZunContainers(r pagination.Page) ([]zunContainer, error) {
	p := r.(zunPage)
	var s map[string]json.RawMessage
	if err := p.ExtractInto(&s); err != nil {
		return nil, err
	}
	var items []zunContainer
	if raw, ok := s[p.key]; ok {
		if err := json.Unmarshal(raw, &items); err != nil {
			return nil, err
		}
	}
	return items, nil
}

// listZun lists every item of a Zun collection of all projects.
func listZun(client *gophercloud.ServiceClient, collection string) pagination.Pager {
	listURL := client.ServiceURL(collection) + "?all_projects=True"
	return pagination.NewPager(client, listURL, func(r pagination.PageResult) pagination.Page {
		return zunPage{LinkedPageBase: pagination.LinkedPageBase{PageResult: r}, listURL: listURL, key: collection}
	})
}

func allZun(ctx context.Context, client *gophercloud.ServiceClient, collection string) ([]zunContainer, error) {
	var all []zunContainer
	err := listZun(client, collection).EachPage(ctx, func(_ context.Context, page pagination.Page) (bool, error) {
		items, err := extractZunContainers(page)
		if err != nil {
			return false, err
		}
		all = append(all, items...)
		return true, nil
	})
	return all, err
}

var zunServiceLabels = []string{"id", "hostname", "service", "adminState", "forced_down", "zone"}

var zunContainerLabels = []string{"uuid", "name", "project_id", "host", "status", "task_state"}

var zunCapsuleLabels = []string{"uuid", "name", "project_id", "host", "status"}

var defaultZunMetrics = []Metric{
	{Name: "agent_state", Labels: zunServiceLabels, Fn: ListZunServices},
	{Name: "total_containers", Fn: ListZunContainers},
	{Name: "container_status", Labels: zunContainerLabels, Fn: nil},
	{Name: "total_capsules", Fn: ListZunCapsules},
	{Name: "capsule_status", Labels: zunCapsuleLabels, Fn: nil},
}

func NewZunExporter(config *ExporterConfig, logger *slog.Logger) (*ZunExporter, error) {
	exporter := ZunExporter{
		BaseOpenStackExporter{
			Name:           "zun",
			ExporterConfig: *config,
			logger:         logger,
		},
	}

	for _, metric := range defaultZunMetrics {
		if !exporter.isSlowMetric(&metric) {
			exporter.AddMetric(metric.Name, metric.Fn, metric.Labels, metric.DeprecatedVersion, nil)
		}
	}

	return &exporter, nil
}

// ListZunServices reports each Zun service (zun-compute, one per node) as
// 1 when zun-api considers it up and 0 when down.
func ListZunServices(ctx context.Context, exporter *BaseOpenStackExporter, ch chan<- prometheus.Metric) error {
	var s struct {
		Services []zunService `json:"services"`
	}
	_, err := exporter.ClientV2.Get(ctx, exporter.ClientV2.ServiceURL("services"), &s, nil)
	if err != nil {
		return err
	}

	for _, service := range s.Services {
		adminState := "enabled"
		if service.Disabled {
			adminState = "disabled"
		}
		state := 0
		if service.State == "up" {
			state = 1
		}
		ch <- prometheus.MustNewConstMetric(exporter.Metrics["agent_state"].Metric,
			prometheus.GaugeValue, float64(state), strconv.Itoa(service.ID), service.Host,
			service.Binary, adminState, strconv.FormatBool(service.ForcedDown), service.AvailabilityZone)
	}

	return nil
}

// ListZunContainers reports every container of all projects with its status.
func ListZunContainers(ctx context.Context, exporter *BaseOpenStackExporter, ch chan<- prometheus.Metric) error {
	containers, err := allZun(ctx, exporter.ClientV2, "containers")
	if err != nil {
		return err
	}

	ch <- prometheus.MustNewConstMetric(exporter.Metrics["total_containers"].Metric,
		prometheus.GaugeValue, float64(len(containers)))

	for _, c := range containers {
		ch <- prometheus.MustNewConstMetric(exporter.Metrics["container_status"].Metric,
			prometheus.GaugeValue, float64(mapZunContainerStatus(c.Status)),
			c.UUID, c.Name, c.ProjectID, c.Host, c.Status, c.TaskState)
	}

	return nil
}

// ListZunCapsules reports every capsule of all projects with its status.
func ListZunCapsules(ctx context.Context, exporter *BaseOpenStackExporter, ch chan<- prometheus.Metric) error {
	capsules, err := allZun(ctx, exporter.ClientV2, "capsules")
	if err != nil {
		return err
	}

	ch <- prometheus.MustNewConstMetric(exporter.Metrics["total_capsules"].Metric,
		prometheus.GaugeValue, float64(len(capsules)))

	for _, c := range capsules {
		ch <- prometheus.MustNewConstMetric(exporter.Metrics["capsule_status"].Metric,
			prometheus.GaugeValue, float64(mapZunCapsuleStatus(c.Status)),
			c.UUID, c.Name, c.ProjectID, c.Host, c.Status)
	}

	return nil
}
