package endtoend

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.kenn.io/kata/internal/cli"
	"go.kenn.io/kata/internal/cli/clitest"
	"go.kenn.io/kata/internal/cli/realdaemon"
	"go.kenn.io/kata/internal/db"
)

func TestList_Parent(t *testing.T) {
	env, dir, projectID := realdaemon.SetupCLIWorkspace(t)
	ctx := t.Context()
	parent := realdaemon.CreateIssue(t, env, projectID, "parent issue")
	openChild := realdaemon.CreateIssue(t, env, projectID, "open child")
	closedChild := realdaemon.CreateIssue(t, env, projectID, "closed child")
	realdaemon.CreateIssue(t, env, projectID, "unrelated issue")
	realdaemon.CreateLinkViaHTTP(t, env, projectID, openChild, "parent", parent)
	realdaemon.CreateLinkViaHTTP(t, env, projectID, closedChild, "parent", parent)
	require.NoError(t, closeIssueHTTP(ctx, env, projectID, closedChild))

	parentIssue := realdaemon.FetchIssueViaHTTP(t, env, projectID, parent).Issue
	other, err := env.DB.CreateProject(ctx, "other-project")
	require.NoError(t, err)
	foreign, _, err := env.DB.CreateIssue(ctx, db.CreateIssueParams{
		ProjectID: other.ID, Title: "foreign child", Author: "fixture",
	})
	require.NoError(t, err)
	_, err = env.DB.CreateLink(ctx, db.CreateLinkParams{
		FromIssueID: foreign.ID, ToIssueID: parentIssue.ID, Type: "parent", Author: "fixture",
	})
	require.NoError(t, err)

	jsonTitles := func(args ...string) []string {
		t.Helper()
		var response struct {
			Issues []struct {
				Title string `json:"title"`
			} `json:"issues"`
		}
		require.NoError(t, json.Unmarshal([]byte(realdaemon.RunCLI(t, env, dir, args...)), &response))
		titles := make([]string, len(response.Issues))
		for i, issue := range response.Issues {
			titles[i] = issue.Title
		}
		return titles
	}

	t.Run("agent rows carry each child's status", func(t *testing.T) {
		out := realdaemon.RunCLI(t, env, dir, "--agent", "list", "--parent", parent, "--status", "all")
		assert.Contains(t, out, "OK list count=2 complete=true\n")
		assert.Regexp(t, `(?m)^- issue=`+openChild+` status=open .*title="open child"`, out)
		assert.Regexp(t, `(?m)^- issue=`+closedChild+` status=closed .*title="closed child"`, out)
		assert.NotContains(t, out, "unrelated issue")
		assert.NotContains(t, out, "parent issue")
		assert.NotContains(t, out, "foreign child")
	})

	t.Run("default status lists open children only", func(t *testing.T) {
		assert.Equal(t, []string{"open child"}, jsonTitles("--json", "list", "--parent", parent))
	})

	t.Run("status closed", func(t *testing.T) {
		assert.Equal(t, []string{"closed child"},
			jsonTitles("--json", "list", "--parent", parent, "--status", "closed"))
	})

	t.Run("human output", func(t *testing.T) {
		out := realdaemon.RunCLI(t, env, dir, "list", "--parent", parent, "--status", "all")
		assert.Contains(t, out, "open child")
		assert.Contains(t, out, "closed child")
		assert.NotContains(t, out, "unrelated issue")
		assert.NotContains(t, out, "parent issue")
	})

	t.Run("limit applies after the filter", func(t *testing.T) {
		assert.Equal(t, []string{"open child"},
			jsonTitles("--json", "list", "--parent", parent, "--status", "all", "--sort", "oldest", "--limit", "1"))
	})

	t.Run("parent given as a ULID", func(t *testing.T) {
		assert.Equal(t, []string{"open child"}, jsonTitles("--json", "list", "--parent", parentIssue.UID))
	})

	t.Run("a leaf lists nothing", func(t *testing.T) {
		assert.Equal(t, "OK list count=0 complete=true", realdaemon.RunCLI(t, env, dir, "--agent", "list", "--parent", openChild))
	})

	t.Run("all projects includes children elsewhere", func(t *testing.T) {
		for _, ref := range []string{"kata#" + parent, parentIssue.UID} {
			stdout, stderr, err := clitest.ExecuteRootCapture(t, clitest.ContextWithBaseURL(ctx, env.URL),
				"--json", "list", "--all", "--parent", ref, "--status", "all")
			require.NoError(t, err, "%s", stderr)
			var response struct {
				Issues []struct {
					Title string `json:"title"`
				} `json:"issues"`
			}
			require.NoError(t, json.Unmarshal([]byte(stdout), &response))
			titles := make([]string, len(response.Issues))
			for i, issue := range response.Issues {
				titles[i] = issue.Title
			}
			assert.ElementsMatch(t, []string{"open child", "closed child", "foreign child"}, titles, ref)
		}
	})

	t.Run("unknown parent is not found", func(t *testing.T) {
		for _, ref := range []string{"zzzz9", "01ARZ3NDEKTSV4RRFFQ69G5FAV"} {
			_, err := realdaemon.RunCLICapture(t, env, dir, "list", "--parent", ref)
			ce := clitest.RequireCLIError(t, err, cli.ExitNotFound)
			assert.Equal(t, cli.KindNotFound, ce.Kind, ref)
		}
	})

	t.Run("parent in another project", func(t *testing.T) {
		otherParent, _, err := env.DB.CreateIssue(ctx, db.CreateIssueParams{
			ProjectID: other.ID, Title: "other parent", Author: "fixture",
		})
		require.NoError(t, err)
		adopted, _, err := env.DB.CreateIssue(ctx, db.CreateIssueParams{
			ProjectID: projectID, Title: "adopted child", Author: "fixture",
		})
		require.NoError(t, err)
		_, err = env.DB.CreateLink(ctx, db.CreateLinkParams{
			FromIssueID: adopted.ID, ToIssueID: otherParent.ID, Type: "parent", Author: "fixture",
		})
		require.NoError(t, err)

		assert.Equal(t, []string{"adopted child"},
			jsonTitles("--json", "list", "--parent", "other-project#"+otherParent.ShortID))
	})

	t.Run("soft-deleted parent is not found", func(t *testing.T) {
		deletedParent, _, err := env.DB.CreateIssue(ctx, db.CreateIssueParams{
			ProjectID: projectID, Title: "deleted parent", Author: "fixture",
		})
		require.NoError(t, err)
		orphan, _, err := env.DB.CreateIssue(ctx, db.CreateIssueParams{
			ProjectID: projectID, Title: "orphaned child", Author: "fixture",
		})
		require.NoError(t, err)
		_, err = env.DB.CreateLink(ctx, db.CreateLinkParams{
			FromIssueID: orphan.ID, ToIssueID: deletedParent.ID, Type: "parent", Author: "fixture",
		})
		require.NoError(t, err)
		_, _, _, err = env.DB.SoftDeleteIssue(ctx, deletedParent.ID, "fixture", "")
		require.NoError(t, err)

		for _, ref := range []string{deletedParent.ShortID, deletedParent.UID} {
			_, err := realdaemon.RunCLICapture(t, env, dir, "list", "--parent", ref)
			ce := clitest.RequireCLIError(t, err, cli.ExitNotFound)
			assert.Equal(t, cli.KindNotFound, ce.Kind, ref)
		}
	})

	t.Run("empty-result hint keeps the parent filter", func(t *testing.T) {
		finished := realdaemon.CreateIssue(t, env, projectID, "finished parent")
		doneChild := realdaemon.CreateIssue(t, env, projectID, "done child")
		realdaemon.CreateLinkViaHTTP(t, env, projectID, doneChild, "parent", finished)
		require.NoError(t, closeIssueHTTP(ctx, env, projectID, doneChild))

		var got struct {
			Hints []cli.Hint `json:"hints"`
		}
		require.NoError(t, json.Unmarshal([]byte(realdaemon.RunCLI(t, env, dir, "--json", "list", "--parent", finished)), &got))
		require.Len(t, got.Hints, 1)
		assert.Equal(t, "excluded_closed", got.Hints[0].Code)
		assert.Contains(t, got.Hints[0].Message, "no open issues match the filters; 1 closed match; see ")
		assert.Contains(t, got.Hints[0].Next, "--parent "+finished)
	})

	t.Run("empty parent is rejected", func(t *testing.T) {
		_, err := realdaemon.RunCLICapture(t, env, dir, "list", "--parent", "")
		ce := clitest.RequireCLIError(t, err, cli.ExitValidation)
		assert.Contains(t, ce.Message, "not a valid issue ref")
	})
}
