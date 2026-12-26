package main

import (
	"github.com/steampixel007/Dipper/internal/core"
	"github.com/steampixel007/Dipper/internal/source"
)

type submissionPlan struct {
	Selected   []Resource
	New        []Resource
	IDs        []string
	Incomplete int
	Completed  int
	Failed     int
}

func (s *State) planSubmission() submissionPlan {
	var plan submissionPlan
	if s.VersionSetup && s.TitleSetup && !s.Backfill && !hasTitleConditions(s.Rule) {
		return plan
	}
	cache := s.resourceListSnapshot()
	signature := submissionPlanSignature(s, cache)
	if cache.planReady && cache.planSignature == signature {
		return cache.plan
	}
	hashes := s.historyHashes
	if hashes == nil && len(s.History) > 0 {
		hashes = buildResourceHashes(s.History)
		s.historyHashes = hashes
	}
	var downloadLookup downloadLookup
	if !s.Editing || s.Backfill {
		downloadLookup = s.downloadLookup
		if downloadLookup.byHash == nil && len(s.Downloads) > 0 {
			downloadLookup = indexDownloads(s.Downloads)
		}
	}
	seen := make(map[string]bool)
	for _, resource := range s.resources() {
		matches, _ := cache.match(resource, s.Rule)
		if !matches || !s.Checked[resource.ID] {
			continue
		}
		plan.Selected = append(plan.Selected, resource)
		if s.Editing && !s.Backfill {
			continue
		}
		hash := s.resourceHashes[resource.ID]
		if hash == "" {
			hash = hashes[resource.ID]
		}
		identity := "resource:" + resource.ID
		if hash != "" {
			identity = "hash:" + hash
		}
		var download Download
		var exists bool
		if hash != "" {
			if index, ok := downloadLookup.byHash[hash]; ok {
				download, exists = s.Downloads[index], true
			}
		}
		if !exists {
			if index, ok := downloadLookup.byResource[resource.ID]; ok {
				download, exists = s.Downloads[index], true
			}
		}
		if exists && download.ID != "" {
			identity = "hash:" + download.ID
		}
		if seen[identity] {
			continue
		}
		seen[identity] = true
		if exists {
			switch {
			case download.Failed:
				plan.Failed++
			case download.Progress >= 1:
				plan.Completed++
			default:
				plan.Incomplete++
			}
			continue
		}
		plan.New = append(plan.New, resource)
		plan.IDs = append(plan.IDs, resource.ID)
	}
	cache.planSignature = signature
	cache.planReady = true
	cache.plan = plan
	s.resourceListCache = cache
	return plan
}

func buildResourceHashes(resources []source.Resource) map[string]string {
	hashes := make(map[string]string, len(resources))
	for _, resource := range resources {
		if hash, err := core.ResourceHash(core.Resource{Magnet: resource.Magnet}); err == nil {
			hashes[resource.ID] = hash
		}
	}
	return hashes
}

// Preview matching checks IDs and display fields. A magnet can change independently.
func (entry *groupPreviewEntry) historyHashes(rows []source.Resource) map[string]string {
	if entry.hashes != nil {
		for i := range rows {
			if entry.magnets[i] != rows[i].Magnet {
				entry.hashes = nil
				break
			}
		}
	}
	if entry.hashes == nil {
		entry.magnets = make([]string, len(rows))
		for i := range rows {
			entry.magnets[i] = rows[i].Magnet
		}
		entry.hashes = buildResourceHashes(rows)
	}
	return entry.hashes
}

func submissionPlanSignature(s *State, cache resourceListCache) uint64 {
	hash := cache.signature
	for _, value := range []bool{s.Editing, s.Backfill, s.VersionSetup, s.TitleSetup} {
		if value {
			hash = hashUint64(hash, 1)
		} else {
			hash = hashUint64(hash, 0)
		}
	}
	needDownloadIdentity := !s.Editing || s.Backfill
	for _, resource := range cache.matching {
		if s.Checked[resource.ID] {
			hash = hashUint64(hash, 1)
			if needDownloadIdentity {
				hash = hashString(hash, s.resourceHashes[resource.ID])
			}
		} else {
			hash = hashUint64(hash, 0)
		}
	}
	if !needDownloadIdentity {
		return hash
	}
	// Publishing history invalidates the plan even when only magnets change.
	if !s.resourceListManaged {
		hash = hashUint64(hash, uint64(len(s.History)))
		for _, resource := range s.History {
			hash = hashString(hash, resource.ID)
			hash = hashString(hash, resource.Magnet)
		}
	}
	// projectTransfers invalidates the plan on membership, completion or failure changes.
	if s.downloadBases != nil {
		return hashUint64(hash, 1)
	}
	hash = hashUint64(hash, 0)
	hash = hashUint64(hash, uint64(len(s.Downloads)))
	for _, download := range s.Downloads {
		hash = hashString(hash, download.ID)
		hash = hashString(hash, download.ResourceID)
		flags := uint64(0)
		if download.Failed {
			flags |= 1
		}
		if download.Progress >= 1 {
			flags |= 2
		}
		hash = hashUint64(hash, flags)
	}
	return hash
}
