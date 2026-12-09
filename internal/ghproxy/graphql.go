package ghproxy

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/vektah/gqlparser/v2/ast"
	"github.com/vektah/gqlparser/v2/parser"

	"github.com/jcwearn/agent-hub/internal/store"
)

// GraphQL decides a request to the GraphQL endpoint. Queries are reads and
// are allowed. Every mutation field in the document is checked, whichever
// operation the request names, through aliases and fragments; the strictest
// verdict wins. It also returns the mutation names, for the audit log.
func (p *Policy) GraphQL(ctx context.Context, body []byte) (d Decision, mutations []string) {
	var req struct {
		Query     string         `json:"query"`
		Variables map[string]any `json:"variables"`
	}
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	if err := dec.Decode(&req); err != nil || strings.TrimSpace(req.Query) == "" {
		return deny("not a GraphQL request"), nil
	}
	doc, err := parser.ParseQuery(&ast.Source{Input: req.Query})
	if err != nil {
		return deny(fmt.Sprintf("the query does not parse: %v", err)), nil
	}
	if len(doc.Operations) == 0 {
		return deny("the document has no operation"), nil
	}

	var (
		names   []string
		verdict *Decision
	)
	for _, op := range doc.Operations {
		switch op.Operation {
		case ast.Query:
			continue
		case ast.Mutation:
		default:
			return deny(fmt.Sprintf("%s operations are not allowed", op.Operation)), names
		}
		fields, err := mutationFields(op.SelectionSet, doc.Fragments, map[string]bool{})
		if err != nil {
			return deny(err.Error()), names
		}
		for _, f := range fields {
			names = append(names, f.Name)
			d := p.mutation(ctx, f, req.Variables)
			if verdict == nil {
				verdict = &d
			} else {
				*verdict = worse(*verdict, d)
			}
		}
	}
	if verdict == nil {
		return allow("read"), nil
	}
	return *verdict, names
}

// mutationFields flattens a mutation's top-level selection set: the fields
// written directly, and those pulled in through fragment spreads and inline
// fragments. An undefined or cyclic fragment is an error.
func mutationFields(set ast.SelectionSet, frags ast.FragmentDefinitionList, seen map[string]bool) ([]*ast.Field, error) {
	var out []*ast.Field
	for _, sel := range set {
		switch s := sel.(type) {
		case *ast.Field:
			if s.Name != "__typename" {
				out = append(out, s)
			}
		case *ast.InlineFragment:
			fields, err := mutationFields(s.SelectionSet, frags, seen)
			if err != nil {
				return nil, err
			}
			out = append(out, fields...)
		case *ast.FragmentSpread:
			def := frags.ForName(s.Name)
			if def == nil {
				return nil, fmt.Errorf("fragment %q is not defined", s.Name)
			}
			if seen[s.Name] {
				return nil, fmt.Errorf("fragment %q spreads itself", s.Name)
			}
			seen[s.Name] = true
			fields, err := mutationFields(def.SelectionSet, frags, seen)
			if err != nil {
				return nil, err
			}
			out = append(out, fields...)
		default:
			return nil, fmt.Errorf("unexpected selection %T", sel)
		}
	}
	return out, nil
}

// mutationRule decides one mutation from its resolved input argument.
type mutationRule func(ctx context.Context, p *Policy, in map[string]any) Decision

// mutationRules are the mutations agents may make, or may ask for. Any
// mutation not listed is refused.
var mutationRules = map[string]mutationRule{
	"createPullRequest": func(ctx context.Context, p *Policy, in map[string]any) Decision {
		return p.onNode(ctx, in, "repositoryId", func(Node) Decision { return allow("open a PR") })
	},
	"addComment": func(ctx context.Context, p *Policy, in map[string]any) Decision {
		return p.onNode(ctx, in, "subjectId", func(Node) Decision { return allow("comment") })
	},
	"createIssue": func(ctx context.Context, p *Policy, in map[string]any) Decision {
		return p.onNode(ctx, in, "repositoryId", func(Node) Decision {
			if hasItems(in["labelIds"]) {
				return labelsOn(Node{})
			}
			return allow("open an issue")
		})
	},
	"updatePullRequest": func(ctx context.Context, p *Policy, in map[string]any) Decision {
		return p.editNode(ctx, in, "pullRequestId")
	},
	"updateIssue": func(ctx context.Context, p *Policy, in map[string]any) Decision {
		return p.editNode(ctx, in, "id")
	},
	"markPullRequestReadyForReview": func(ctx context.Context, p *Policy, in map[string]any) Decision {
		return p.ownOnly(ctx, in, "pullRequestId", "mark ready for review")
	},
	"convertPullRequestToDraft": func(ctx context.Context, p *Policy, in map[string]any) Decision {
		return p.ownOnly(ctx, in, "pullRequestId", "convert to draft")
	},
	"closePullRequest": func(ctx context.Context, p *Policy, in map[string]any) Decision {
		return p.closeNode(ctx, in, "pullRequestId")
	},
	"closeIssue": func(ctx context.Context, p *Policy, in map[string]any) Decision {
		return p.closeNode(ctx, in, "issueId")
	},
	"addLabelsToLabelable": func(ctx context.Context, p *Policy, in map[string]any) Decision {
		return p.onNode(ctx, in, "labelableId", func(n Node) Decision { return p.addLabels(ctx, n, in) })
	},
	"removeLabelsFromLabelable": func(ctx context.Context, p *Policy, in map[string]any) Decision {
		return p.onNode(ctx, in, "labelableId", labelsOn)
	},
	"addPullRequestReview": func(ctx context.Context, p *Policy, in map[string]any) Decision {
		return p.onNode(ctx, in, "pullRequestId", func(Node) Decision { return reviewEvent(in) })
	},
	"submitPullRequestReview": func(ctx context.Context, p *Policy, in map[string]any) Decision {
		key := "pullRequestReviewId"
		if _, ok := in["pullRequestId"]; ok {
			key = "pullRequestId"
		}
		return p.onNode(ctx, in, key, func(Node) Decision { return reviewEvent(in) })
	},
	"addPullRequestReviewThread": func(ctx context.Context, p *Policy, in map[string]any) Decision {
		key := "pullRequestReviewId"
		if _, ok := in["pullRequestId"]; ok {
			key = "pullRequestId"
		}
		return p.onNode(ctx, in, key, func(Node) Decision { return allow("review comment") })
	},
}

func (p *Policy) mutation(ctx context.Context, f *ast.Field, vars map[string]any) Decision {
	rule, ok := mutationRules[f.Name]
	if !ok {
		name := strings.ToLower(f.Name)
		switch {
		case strings.Contains(name, "merge") || strings.Contains(name, "enqueue"):
			return deny(f.Name + ": merging PRs is never allowed")
		case strings.HasPrefix(name, "delete"):
			return deny(f.Name + ": deleting is never allowed")
		}
		return deny(fmt.Sprintf("mutation %s is not on the allowlist", f.Name))
	}
	arg := f.Arguments.ForName("input")
	if arg == nil {
		return deny(f.Name + ": no input argument")
	}
	v, err := arg.Value.Value(vars)
	in, isMap := v.(map[string]any)
	if err != nil || !isMap {
		return deny(f.Name + ": could not read its input")
	}
	d := rule(ctx, p, in)
	d.Reason = f.Name + ": " + d.Reason
	return d
}

// onNode resolves the node in[key], checks its repo is in the registry, and
// lets then decide.
func (p *Policy) onNode(ctx context.Context, in map[string]any, key string, then func(Node) Decision) Decision {
	id, _ := in[key].(string)
	if id == "" {
		return deny("no " + key)
	}
	n, err := p.Facts.Node(ctx, id)
	if err != nil {
		return deny(fmt.Sprintf("could not look up %s: %v", key, err))
	}
	if n.Repo == "" {
		return deny(key + " belongs to no repository")
	}
	if _, d, ok := p.repo(n.Repo); !ok {
		return d
	}
	d := then(n)
	d.Repos = appendNew(d.Repos, n.Repo)
	for i := range d.Asks {
		d.Asks[i].Repo = strings.ToLower(n.Repo)
	}
	return d
}

// labelsOn needs approval for a label change on n; the repo is filled in by
// onNode.
func labelsOn(n Node) Decision {
	return approve("labels can drive release workflows").asking(store.ActionLabel, "", number(n.Number))
}

// addLabels allows only release labels (freeLabels) on the agent's own PR or
// issue n, from the same repo; any other label change needs approval.
func (p *Policy) addLabels(ctx context.Context, n Node, in map[string]any) Decision {
	ids, _ := in["labelIds"].([]any)
	if !p.isBot(n.Author) || len(ids) == 0 {
		return labelsOn(n)
	}
	for _, v := range ids {
		id, _ := v.(string)
		l, err := p.Facts.Node(ctx, id)
		if err != nil || !freeLabels[l.Name] || !strings.EqualFold(l.Repo, n.Repo) {
			return labelsOn(n)
		}
	}
	return allow("add a release label to the agent's own PR or issue")
}

func closing(n Node) Decision {
	return approve("closing an issue or PR "+n.Author+" opened").asking(store.ActionClose, "", number(n.Number))
}

// editNode: the bot's own PR or issue may be edited; someone else's only
// closed, with approval. Labels always need approval.
func (p *Policy) editNode(ctx context.Context, in map[string]any, key string) Decision {
	return p.onNode(ctx, in, key, func(n Node) Decision {
		if hasItems(in["labelIds"]) {
			return p.addLabels(ctx, n, in)
		}
		if p.isBot(n.Author) {
			return allow("edit the agent's own issue or PR")
		}
		if closesOnlyInput(in, key) {
			return closing(n)
		}
		return deny("opened by " + n.Author + "; agents edit only their own")
	})
}

func (p *Policy) ownOnly(ctx context.Context, in map[string]any, key, what string) Decision {
	return p.onNode(ctx, in, key, func(n Node) Decision {
		if p.isBot(n.Author) {
			return allow(what + " on the agent's own PR")
		}
		return deny("opened by " + n.Author + "; agents change only their own")
	})
}

func (p *Policy) closeNode(ctx context.Context, in map[string]any, key string) Decision {
	return p.onNode(ctx, in, key, func(n Node) Decision {
		if p.isBot(n.Author) {
			return allow("close the agent's own issue or PR")
		}
		return closing(n)
	})
}

// closesOnlyInput reports whether an update input only closes its target.
func closesOnlyInput(in map[string]any, key string) bool {
	if s, _ := in["state"].(string); s != "CLOSED" {
		return false
	}
	for k := range in {
		if k != key && k != "state" && k != "clientMutationId" {
			return false
		}
	}
	return true
}

func reviewEvent(in map[string]any) Decision {
	switch event := in["event"].(type) {
	case nil:
		return allow("start a review")
	case string:
		if strings.EqualFold(event, "APPROVE") {
			return deny("approving PRs is never allowed")
		}
		return allow("review comment")
	default:
		return deny("a review event must be a string")
	}
}

// hasItems reports whether v is a non-empty list, or anything other than a
// list or null (which GitHub would reject, but is refused here first).
func hasItems(v any) bool {
	if v == nil {
		return false
	}
	l, ok := v.([]any)
	return !ok || len(l) > 0
}
