package risk

import "math"

// ProvisionalScores uses maxima over unique findings, not path multiplicity.
// Dimensions are heuristics, not calibrated probabilities or malware claims.
func ProvisionalScores(r *Report) {
	for _, d := range []string{"vulnerabilities", "maintenance", "release_anomalies", "complexity"} {
		r.DirectScores[d] = 0
		r.ExposureScores[d] = 0
	}
	severity := map[string]float64{"critical": 100, "high": 75, "moderate": 50, "medium": 50, "low": 25, "unknown": 60}
	for _, f := range r.Findings {
		score, ok := severity[f.Severity]
		if !ok {
			score = 60
		}
		r.ExposureScores[f.Dimension] = math.Max(r.ExposureScores[f.Dimension], score)
		if f.Direct {
			r.DirectScores[f.Dimension] = math.Max(r.DirectScores[f.Dimension], score)
		}
	}
	r.ExposureScores["complexity"] = math.Min(100, float64(r.Complexity.UniquePackages)/5+float64(r.Complexity.Depth)*3+float64(r.Complexity.MaxFanOut))
	r.DirectScores["complexity"] = math.Min(100, float64(r.DirectDependencyCount))
	complete := r.Status == "completed"
	for _, d := range []string{"vulnerabilities", "maintenance", "release_anomalies", "complexity"} {
		if r.Coverage[d].State != "complete" {
			complete = false
			delete(r.DirectScores, d)
			delete(r.ExposureScores, d)
		}
	}
	if !complete {
		r.Aggregate = nil
		r.Category = ""
		if r.Status == "completed" {
			r.Status = "partial"
		}
		return
	}
	score := .4*r.ExposureScores["vulnerabilities"] + .2*r.ExposureScores["maintenance"] + .25*r.ExposureScores["release_anomalies"] + .15*r.ExposureScores["complexity"]
	r.Aggregate = &score
	r.Category = "low"
	if score >= 75 {
		r.Category = "high"
	} else if score >= 50 {
		r.Category = "elevated"
	} else if score >= 25 {
		r.Category = "moderate"
	}
}
