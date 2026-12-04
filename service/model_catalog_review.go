package service

import (
	"errors"

	"maps"
	"slices"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"gorm.io/gorm"
)

// The official model set and demand signals are review inputs. A supplier
// catalog can contribute offers, never a canonical identity or market status.
type CatalogProduct struct {
	ID               string `json:"public_model"`
	Version          string `json:"model_version"`
	OfficialEvidence string `json:"official_evidence"`
	Status           string `json:"official_status"` // on_sale or retired
	ValidUntil       int64  `json:"valid_until"`
	DemandEvidence   string `json:"demand_evidence"` // recent requests or explicit user demand
	LaunchEvidence   string `json:"launch_evidence"` // optional current flagship launch
}
type CatalogBinding struct {
	ChannelID     int    `json:"channel_id"`
	UpstreamModel string `json:"upstream_model"`
	PublicModel   string `json:"public_model"`
	Version       string `json:"model_version"`
	Evidence      string `json:"identity_evidence"`
	ValidUntil    int64  `json:"valid_until"`
}
type CatalogSource struct {
	ChannelID int    `json:"channel_id"`
	KeyRef    string `json:"key_ref"`
}
type CatalogReviewInput struct {
	Products []CatalogProduct `json:"products"`
	Bindings []CatalogBinding `json:"bindings"`
	Sources  []CatalogSource  `json:"sources"`
}
type CatalogListing struct {
	PublicModel string           `json:"public_model"`
	Decision    string           `json:"decision"`
	Offers      []CatalogBinding `json:"offers"`
}
type CatalogReview struct {
	Unavailable map[int]string   `json:"unavailable_sources,omitempty"`
	Products    []CatalogListing `json:"products"`
	Excluded    []CatalogBinding `json:"unverified_offers"`
}

func ReviewModelCatalog(input CatalogReviewInput, now time.Time) (CatalogReview, error) {
	return reviewModelCatalog(model.DB, input, now.Unix())
}

func reviewModelCatalog(db *gorm.DB, input CatalogReviewInput, now int64) (CatalogReview, error) {
	out := CatalogReview{Unavailable: make(map[int]string)}
	if len(input.Products) == 0 || len(input.Products) > 4096 || len(input.Sources) == 0 || len(input.Sources) > 64 {
		return out, errors.New("canonical products and supplier sources required")
	}
	products := make(map[string]int, len(input.Products))
	for i, p := range input.Products {
		if _, found := products[p.ID]; found || strings.TrimSpace(p.ID) == "" || p.ID != strings.TrimSpace(p.ID) || p.Version == "" {
			return out, errors.New("missing or duplicate canonical ID or version")
		}
		products[p.ID] = i
		decision := "review_supply"
		switch {
		case strings.TrimSpace(p.OfficialEvidence) == "" || p.ValidUntil <= now:
			decision = "identity_unverified"
		case p.Status == "retired":
			decision = "review_retirement"
		case p.Status != "on_sale":
			decision = "sale_status_unverified"
		case strings.TrimSpace(p.DemandEvidence) == "" && strings.TrimSpace(p.LaunchEvidence) == "":
			decision = "observe_demand"
		}
		out.Products = append(out.Products, CatalogListing{PublicModel: p.ID, Decision: decision})
	}
	type offerKey struct {
		id    int
		model string
	}
	bindings := map[offerKey]CatalogBinding{}
	for _, b := range input.Bindings {
		k := offerKey{b.ChannelID, b.UpstreamModel}
		if _, exists := bindings[k]; exists {
			return out, errors.New("ambiguous supplier mapping")
		}
		if _, exists := products[b.PublicModel]; !exists || b.ChannelID <= 0 || b.UpstreamModel == "" {
			return out, errors.New("invalid supplier mapping")
		}
		bindings[k] = b
	}
	seenSources := map[int]bool{}
	for _, source := range input.Sources {
		if source.ChannelID <= 0 || seenSources[source.ChannelID] || len(source.KeyRef) != 64 {
			return out, errors.New("a single scoped catalog per supplier channel is required")
		}
		seenSources[source.ChannelID] = true
		row, err := model.LatestSupplierCatalog(db, source.ChannelID, source.KeyRef)
		if errors.Is(err, gorm.ErrRecordNotFound) {
			out.Unavailable[source.ChannelID] = "catalog_missing"
			continue
		}
		if err != nil {
			return out, err
		}
		if supplierCatalogExpiry(row) <= now {
			out.Unavailable[source.ChannelID] = "catalog_expired"
			continue
		}
		var raw upstreamPricingResponse
		if err := common.UnmarshalJsonStr(row.Payload, &raw); err != nil {
			return out, err
		}
		counts := map[string]int{}
		for _, item := range raw.Data {
			counts[item.ModelName]++
		}
		for _, name := range slices.Sorted(maps.Keys(counts)) {
			b, ok := bindings[offerKey{source.ChannelID, name}]
			if !ok {
				b = CatalogBinding{ChannelID: source.ChannelID, UpstreamModel: name}
			}
			pos, known := products[b.PublicModel]
			if !ok || !known || counts[name] != 1 || b.Version != input.Products[pos].Version || strings.TrimSpace(b.Evidence) == "" || b.ValidUntil <= now {
				out.Excluded = append(out.Excluded, b)
				continue
			}
			product := &out.Products[pos]
			product.Offers = append(product.Offers, b)
			if product.Decision == "review_supply" {
				product.Decision = "review_listing"
			}
		}
	}
	return out, nil
}
