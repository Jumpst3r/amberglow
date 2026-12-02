package mcpserver

import (
	"context"
	"fmt"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Jumpst3r/amberglow/backend/db"
	"github.com/Jumpst3r/amberglow/backend/logging"
)

// registerTagTools adds the tools that manage tags themselves rather than the
// tags on one paper. set_tags could create a tag but nothing could list,
// rename or remove one, so a misspelt tag an agent created stayed forever.
func registerTagTools(server *mcp.Server) {
	registerListTags(server)
	registerRenameTag(server)
	registerDeleteTag(server)
}

// resolveTag finds one of the caller's tags by id or by name (any case).
func resolveTag(userEmail, ref string) (*db.Tag, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return nil, fmt.Errorf("tag is required")
	}
	if looksLikeUUID(ref) {
		t, err := db.GetTagByID(userEmail, ref)
		if err != nil {
			return nil, err
		}
		if t != nil {
			return t, nil
		}
	}
	t, err := db.GetTagByName(userEmail, ref)
	if err != nil {
		return nil, err
	}
	if t == nil {
		return nil, fmt.Errorf("you have no tag named %q (list_tags shows them all)", ref)
	}
	return t, nil
}

func looksLikeUUID(s string) bool {
	if len(s) != 36 {
		return false
	}
	for i, r := range s {
		switch {
		case i == 8 || i == 13 || i == 18 || i == 23:
			if r != '-' {
				return false
			}
		case (r >= '0' && r <= '9') || (r >= 'a' && r <= 'f') || (r >= 'A' && r <= 'F'):
		default:
			return false
		}
	}
	return true
}

// ── list_tags ───────────────────────────────────────────────────────────

type listTagsArgs struct{}

func registerListTags(server *mcp.Server) {
	mcp.AddTool(server, &mcp.Tool{
		Name: "list_tags",
		Description: "List every tag you have, with how many documents in your library carry it. Unused tags are listed too, at zero, so they can be cleaned up with delete_tag. " +
			"Use list_documents with tag=<name> to see the documents behind a tag.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, _ listTagsArgs) (*mcp.CallToolResult, any, error) {
		user := userFromContext(ctx)
		if user == nil {
			return errResult("authentication required"), nil, nil
		}
		tags, err := db.ListTagUsage(user.Email)
		if err != nil {
			logging.Ctx(ctx).Errorf("mcp list_tags: %v", err)
			return errResult("failed to list tags"), nil, nil
		}
		if len(tags) == 0 {
			return textResult("You have no tags yet. set_tags creates them as it applies them."), nil, nil
		}
		var b strings.Builder
		fmt.Fprintf(&b, "%d tag(s):\n\n", len(tags))
		for i, t := range tags {
			fmt.Fprintf(&b, "%d. %s — %d document(s)\n   tag_id: %s\n", i+1, t.Name, t.DocumentCount, t.ID)
		}
		return textResult(b.String()), nil, nil
	})
}

// ── rename_tag ──────────────────────────────────────────────────────────

type renameTagArgs struct {
	Tag     string `json:"tag" jsonschema:"the tag to rename, by name (any case) or tag_id from list_tags"`
	NewName string `json:"new_name" jsonschema:"the tag's new name"`
}

func registerRenameTag(server *mcp.Server) {
	mcp.AddTool(server, &mcp.Tool{
		Name: "rename_tag",
		Description: "Rename one of your tags everywhere it is used. " +
			"If you already have a tag with the new name, the two are merged: every document carrying either ends up with the existing tag, and the renamed one is removed. Use that to fold misspellings or case variants together.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, args renameTagArgs) (*mcp.CallToolResult, any, error) {
		user := userFromContext(ctx)
		if user == nil {
			return errResult("authentication required"), nil, nil
		}
		newName := strings.TrimSpace(args.NewName)
		if newName == "" {
			return errResult("new_name is required"), nil, nil
		}
		tag, err := resolveTag(user.Email, args.Tag)
		if err != nil {
			return errResult(err.Error()), nil, nil
		}
		if tag.Name == newName {
			return textResult(fmt.Sprintf("The tag is already named %q.", newName)), nil, nil
		}
		result, merged, err := db.RenameTag(user.Email, tag.ID, newName)
		if err != nil {
			logging.Ctx(ctx).Errorf("mcp rename_tag: %v", err)
			return errResult("failed to rename the tag"), nil, nil
		}
		if merged {
			return textResult(fmt.Sprintf("Merged %q into your existing tag %q; documents that carried %q now carry %q.", tag.Name, result.Name, tag.Name, result.Name)), nil, nil
		}
		return textResult(fmt.Sprintf("Renamed the tag %q to %q.", tag.Name, result.Name)), nil, nil
	})
}

// ── delete_tag ──────────────────────────────────────────────────────────

type deleteTagArgs struct {
	Tag string `json:"tag" jsonschema:"the tag to delete, by name (any case) or tag_id from list_tags"`
}

func registerDeleteTag(server *mcp.Server) {
	mcp.AddTool(server, &mcp.Tool{
		Name:        "delete_tag",
		Description: "Delete one of your tags. It is removed from every document carrying it; the documents themselves are untouched. This cannot be undone, so say which tag you are deleting and how many papers carry it.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, args deleteTagArgs) (*mcp.CallToolResult, any, error) {
		user := userFromContext(ctx)
		if user == nil {
			return errResult("authentication required"), nil, nil
		}
		tag, err := resolveTag(user.Email, args.Tag)
		if err != nil {
			return errResult(err.Error()), nil, nil
		}
		count := 0
		if usage, err := db.ListTagUsage(user.Email); err == nil {
			for _, u := range usage {
				if u.ID == tag.ID {
					count = u.DocumentCount
				}
			}
		}
		if err := db.DeleteTag(user.Email, tag.ID); err != nil {
			logging.Ctx(ctx).Errorf("mcp delete_tag: %v", err)
			return errResult("failed to delete the tag"), nil, nil
		}
		return textResult(fmt.Sprintf("Deleted the tag %q; it was removed from %d document(s).", tag.Name, count)), nil, nil
	})
}
