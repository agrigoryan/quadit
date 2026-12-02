// The GitHub source: a repository's issues and their comments.

package importer

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/agrigoryan/quadit/internal/core"
)

// github reads a repository's issues (not its pull requests) with their
// comments, from GitHub's API. The source is owner/repo.
type github struct{}

func (github) Kind() string { return "github" }

// githubIssue is an issue as GitHub's API lists it: only the fields
// the import uses.
type githubIssue struct {
	Number      int
	Title, Body string
	State       string
	HTMLURL     string `json:"html_url"`
	Comments    int
	PullRequest *struct{} `json:"pull_request"`
	Labels      []struct{ Name string }
	Assignee    *struct{ Login string }
	Milestone   *struct{ Title string }
	StateReason string `json:"state_reason"`
}

// Read reads every issue of the repository named owner/repo, with its
// comments, leaving pull requests out. token=TOKEN reads a private one.
func (github) Read(ctx context.Context, repo string, opts Options, via Service) (Plan, error) {
	plan := Plan{Source: "github"}
	token := opts["token"]
	api := strings.TrimRight(orStr(opts["api"], "https://api.github.com"), "/")
	for page := 1; page < 200; page++ {
		var issues []githubIssue
		if err := getJSON(ctx, via.Client, fmt.Sprintf("%s/repos/%s/issues?state=all&per_page=100&direction=asc&page=%d", api, repo, page), token, &issues); err != nil {
			return plan, err
		}
		for _, is := range issues {
			if is.PullRequest != nil {
				continue
			}
			t := is.task(repo)
			if is.Comments > 0 {
				var err error
				if t.Comments, err = githubComments(ctx, via.Client, api, repo, token, is.Number); err != nil {
					return plan, err
				}
			}
			plan.Tasks = append(plan.Tasks, t)
		}
		if len(issues) < 100 {
			break
		}
	}
	return plan, nil
}

func (is githubIssue) task(repo string) Task {
	t := Task{Ext: repo + "#" + strconv.Itoa(is.Number), Title: is.Title, Description: is.Body, URL: is.HTMLURL, Category: core.CatUnstarted}
	if is.State == "closed" {
		t.Category = core.CatDone
		if is.StateReason == "not_planned" {
			t.Category = core.CatCanceled
		}
	}
	for _, l := range is.Labels {
		t.Labels = append(t.Labels, l.Name)
	}
	if is.Assignee != nil {
		t.Assignee = is.Assignee.Login
	}
	if is.Milestone != nil {
		t.Epic = is.Milestone.Title
	}
	return t
}

func githubComments(ctx context.Context, hc *http.Client, api, repo, token string, issue int) ([]Comment, error) {
	var cs []struct {
		Body      string
		CreatedAt string `json:"created_at"`
		User      struct{ Login string }
	}
	if err := getJSON(ctx, hc, fmt.Sprintf("%s/repos/%s/issues/%d/comments?per_page=100", api, repo, issue), token, &cs); err != nil {
		return nil, err
	}
	var out []Comment
	for _, c := range cs {
		out = append(out, Comment{Author: c.User.Login, At: c.CreatedAt, Body: c.Body})
	}
	return out, nil
}
