package main

import "github.com/steampixel007/Dipper/internal/core"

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
	hashes := make(map[string]string, len(s.History))
	for _, resource := range s.History {
		if resource.Magnet == "" {
			continue
		}
		if hash, err := core.ResourceHash(core.Resource{ID: resource.ID, Magnet: resource.Magnet}); err == nil {
			hashes[resource.ID] = hash
		}
	}
	var byHash, byResource map[string]Download
	if len(s.Downloads) > 0 && (!s.Editing || s.Backfill) {
		byHash = make(map[string]Download, len(s.Downloads))
		byResource = make(map[string]Download, len(s.Downloads))
		for _, download := range s.Downloads {
			if download.ID != "" {
				byHash[download.ID] = download
			}
			if download.ResourceID != "" {
				byResource[download.ResourceID] = download
			}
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
		download, exists := byHash[hash]
		if !exists {
			download, exists = byResource[resource.ID]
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
	hash = hashUint64(hash, uint64(len(s.History)))
	for _, resource := range s.History {
		hash = hashString(hash, resource.ID)
		hash = hashString(hash, resource.Magnet)
	}
	if s.downloadQueueRevision != 0 {
		hash = hashUint64(hash, 1)
		hash = hashUint64(hash, s.downloadQueueRevision)
		return hash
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
