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
	hashes := s.historyHashes
	if hashes == nil && len(s.History) > 0 {
		hashes = buildResourceHashes(coreResources(s.History))
		s.historyHashes = hashes
	}
	matching := s.resourceListSnapshot().matchingIDs
	if matching == nil {
		matching = make(map[string]struct{})
	}
	downloadLookup := s.downloadLookup
	if downloadLookup.byHash == nil && len(s.Downloads) > 0 {
		downloadLookup = indexDownloads(s.Downloads)
	}
	seen := make(map[string]bool)
	for _, resource := range s.resources() {
		if _, matches := matching[resource.ID]; !matches || !s.Checked[resource.ID] {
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
	return plan
}

func buildResourceHashes(resources []core.Resource) map[string]string {
	hashes := make(map[string]string, len(resources))
	for _, resource := range resources {
		if hash, err := core.ResourceHash(resource); err == nil {
			hashes[resource.ID] = hash
		}
	}
	return hashes
}
