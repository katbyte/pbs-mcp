package tools

import (
	"context"
	"errors"
	"fmt"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func registerNotifyTools(r *registry) {
	type testIn struct {
		Name string `json:"name" jsonschema:"the target, as notification_target_list names it"`
	}
	add(r, writeTool, &mcp.Tool{
		Name:        "notification_target_test",
		Description: "Send a test notification to one of the server's notification targets, such as a mail address, a Gotify server or a webhook, to see that word of a job reaches it. It fails, saying why, when the target cannot be reached or refuses it.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in testIn) (*mcp.CallToolResult, changed, error) {
		if in.Name == "" {
			return nil, changed{}, errors.New("name is required: the target, as notification_target_list names it")
		}
		if _, err := r.pbs.PostConfigNotificationsTargetsByNameTest(ctx, in.Name); err != nil {
			return nil, changed{}, fmt.Errorf("the test notification did not reach %s: %w", in.Name, err)
		}
		out := changed{Changes: []string{}}
		out.did("", "sent a test notification to %s", in.Name)

		return nil, out, nil
	})
}
