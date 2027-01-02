package api

import "tagproof/server/internal/store"

// A report is finished when something came of it. These are the steps from the result to a site that stays repaired. What
// is done is read from what the team did, never from a box that somebody ticked.
type auditStep struct {
	Title, Text, Href, Do string
	Done, Next            bool
}

// auditSteps orders them for the reader: an owner decides and hands over, an analyst repairs and proves. A viewer has none.
func auditSteps(a *store.Audit, owner bool, work *workBox, canFollow, daily, again, shared bool) []auditStep {
	if work == nil {
		return nil
	}
	approve := auditStep{Title: "Approve the report", Text: "Read it once. Then it can go to a client.", Href: "#send", Do: "Read and approve", Done: a.ApprovedBy != ""}
	if approve.Done {
		approve.Text = "Approved by " + a.ApprovedBy + "."
	}
	give := auditStep{Title: "Give it to somebody", Text: "One person looks after the repair.", Href: "#team-work", Do: "Choose a person", Done: work.Task != nil}
	if give.Done {
		give.Text = "With " + work.Task.Name + "."
	}
	share := auditStep{Title: "Share it", Text: "A link that shows only this report.", Href: "#send", Do: "Create the link", Done: shared}
	if share.Done {
		share.Text = "The link works."
	}
	check := auditStep{Title: "Prove the repair", Text: "Check the same pages again after the change.", Href: "#again", Do: "Check again", Done: again}
	if check.Done {
		check.Text = "A later audit compared the results."
	}
	watch := auditStep{Title: "Keep it that way", Text: "Repeat the visits every morning.", Href: "#daily", Do: "Turn on daily checks", Done: daily}
	if watch.Done {
		watch.Text = "Checked every day."
	}
	list := []auditStep{give, check, approve, watch}
	if owner {
		list = []auditStep{approve, give, share, watch}
	}
	if !canFollow && !daily { // no tool was seen, so there is nothing to repeat
		list = list[:len(list)-1]
	}
	for i := range list {
		if !list[i].Done {
			list[i].Next = true
			break
		}
	}
	return list
}
