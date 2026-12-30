package todo

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/maksimkurb/cublyverse/internal/auth"
	"github.com/maksimkurb/cublyverse/internal/bot"
	"github.com/maksimkurb/cublyverse/internal/feature"
	"github.com/maksimkurb/cublyverse/internal/mcpserver"
)

// Feature exposes the to-do lists to MCP clients and the assistant. The lists
// have no bot commands and no background jobs.
type Feature struct{ service *Service }

var _ feature.Feature = (*Feature)(nil)

// NewFeature returns the feature around service.
func NewFeature(service *Service) *Feature { return &Feature{service: service} }

// Name is the stable feature identifier.
func (f *Feature) Name() string { return "todo" }

// RegisterBot does nothing: the lists live in the WebApp.
func (f *Feature) RegisterBot(*bot.Router) {}

// Jobs returns no background tasks.
func (f *Feature) Jobs() []feature.Job { return nil }

// RegisterMCP adds the to-do tools. They belong to the reminders section and
// use its scopes.
func (f *Feature) RegisterMCP(server *mcpserver.Server) {
	no := false
	mcpserver.AddTool(server, &mcp.Tool{
		Name:  "todo_lists",
		Title: "Show to-do lists",
		Description: "Show the to-do lists the current user has access to, with their items. " +
			"A list holds things to do without a time; reminders with a time are reminders_*.",
		Annotations: &mcp.ToolAnnotations{Title: "Show to-do lists", ReadOnlyHint: true, OpenWorldHint: &no},
	}, f.mcpLists)
	mcpserver.AddTool(server, &mcp.Tool{
		Name:  "todo_add",
		Title: "Add things to a to-do list",
		Description: "Add one or several things to a to-do list, all in one call. The list is named by id or title; " +
			"with create_list an unknown title makes a new list (items may then be empty). " +
			"Returns the whole list. Groceries and household goods to buy go to food_shopping_add, not here.",
		Annotations: &mcp.ToolAnnotations{Title: "Add things to a to-do list", DestructiveHint: &no, OpenWorldHint: &no},
	}, f.mcpAdd)
	mcpserver.AddTool(server, &mcp.Tool{
		Name:  "todo_update",
		Title: "Update a to-do item",
		Description: "Mark one item of a to-do list as done or not done, or change its text. " +
			"Take the item id from todo_lists. Returns the whole list.",
		Annotations: &mcp.ToolAnnotations{Title: "Update a to-do item", DestructiveHint: &no, IdempotentHint: true, OpenWorldHint: &no},
	}, f.mcpUpdate)
}

type mcpListsInput struct {
	List string `json:"list,omitempty" jsonschema:"id or title of one list. Omit to show every list"`
}

type mcpAddInput struct {
	List       string   `json:"list,omitempty" jsonschema:"id or title of the list. May be omitted when the user has exactly one list"`
	Items      []string `json:"items,omitempty" jsonschema:"things to do in the user's language, one per element, up to 500 characters each"`
	CreateList bool     `json:"create_list,omitempty" jsonschema:"create a list with this title when there is none. Only when the user asked for a new list"`
}

type mcpUpdateInput struct {
	List string  `json:"list" jsonschema:"id or title of the list"`
	Item string  `json:"item" jsonschema:"item id (UUID) returned by todo_lists"`
	Done *bool   `json:"done,omitempty" jsonschema:"true marks the item as done, false returns it to the open ones"`
	Text *string `json:"text,omitempty" jsonschema:"new text of the item. Omit to keep it"`
}

type mcpListsOutput struct {
	Lists []mcpList `json:"lists" jsonschema:"to-do lists, oldest first; empty when there are none"`
}

type mcpList struct {
	ID    string    `json:"id" jsonschema:"list id (UUID)"`
	Title string    `json:"title" jsonschema:"title of the list"`
	With  []string  `json:"shared_with" jsonschema:"names of the other people who see and change the list"`
	Items []mcpItem `json:"items" jsonschema:"things to do, oldest first"`
}

type mcpItem struct {
	ID   string `json:"id" jsonschema:"item id (UUID)"`
	Text string `json:"text" jsonschema:"what to do"`
	Done bool   `json:"done" jsonschema:"whether it is done"`
}

func (f *Feature) mcpLists(ctx context.Context, _ *mcp.CallToolRequest, in mcpListsInput) (*mcp.CallToolResult, mcpListsOutput, error) {
	user, err := caller(ctx, auth.ScopeRemindersRead)
	if err != nil {
		return nil, mcpListsOutput{}, err
	}
	lists, err := f.service.Lists(ctx, user)
	if err != nil {
		return nil, mcpListsOutput{}, toolError(err)
	}
	if strings.TrimSpace(in.List) != "" {
		list, err := findList(lists, in.List)
		if err != nil {
			return nil, mcpListsOutput{}, err
		}
		lists = []List{list}
	}
	out := mcpListsOutput{Lists: make([]mcpList, len(lists))}
	for i, list := range lists {
		out.Lists[i] = listToMCP(list, user)
	}
	return nil, out, nil
}

func (f *Feature) mcpAdd(ctx context.Context, _ *mcp.CallToolRequest, in mcpAddInput) (*mcp.CallToolResult, mcpList, error) {
	user, err := caller(ctx, auth.ScopeRemindersWrite)
	if err != nil {
		return nil, mcpList{}, err
	}
	// Checked before a new list is made, so a bad item does not leave one behind.
	if len(in.Items) > 0 || !in.CreateList {
		if _, err := cleanItems(in.Items); err != nil {
			return nil, mcpList{}, err
		}
		if len(in.Items) > MaxItems {
			return nil, mcpList{}, fmt.Errorf("at most %d items fit in a list", MaxItems)
		}
	}
	lists, err := f.service.Lists(ctx, user)
	if err != nil {
		return nil, mcpList{}, toolError(err)
	}
	list, err := findList(lists, in.List)
	if errors.Is(err, errNoList) && in.CreateList {
		list, err = f.service.Create(ctx, user, in.List)
	}
	if err == nil && len(in.Items) > 0 {
		list, err = f.service.AddItems(ctx, user, list.ID, in.Items)
	}
	if err != nil {
		return nil, mcpList{}, toolError(err)
	}
	return nil, listToMCP(list, user), nil
}

func (f *Feature) mcpUpdate(ctx context.Context, _ *mcp.CallToolRequest, in mcpUpdateInput) (*mcp.CallToolResult, mcpList, error) {
	user, err := caller(ctx, auth.ScopeRemindersWrite)
	if err != nil {
		return nil, mcpList{}, err
	}
	if in.Done == nil && in.Text == nil {
		return nil, mcpList{}, errors.New("give done or text")
	}
	lists, err := f.service.Lists(ctx, user)
	if err != nil {
		return nil, mcpList{}, toolError(err)
	}
	list, err := findList(lists, in.List)
	if err != nil {
		return nil, mcpList{}, err
	}
	list, err = f.service.UpdateItem(ctx, user, list.ID, in.Item, ItemPatch{Text: in.Text, Done: in.Done})
	if err != nil {
		return nil, mcpList{}, toolError(err)
	}
	return nil, listToMCP(list, user), nil
}

// errNoList means no list has the given id or title.
var errNoList = errors.New("no such to-do list")

// findList picks a list by id or title; without a reference the only list.
func findList(lists []List, ref string) (List, error) {
	ref = strings.TrimSpace(ref)
	titles := make([]string, len(lists))
	var found []List
	for i, list := range lists {
		if list.ID == ref {
			return list, nil
		}
		titles[i] = "«" + list.Title + "»"
		if ref == "" || strings.EqualFold(list.Title, ref) {
			found = append(found, list)
		}
	}
	known := "the user has no lists"
	if len(lists) > 0 {
		known = "the user's lists: " + strings.Join(titles, ", ")
	}
	switch {
	case len(found) == 1:
		return found[0], nil
	case len(found) == 0:
		return List{}, fmt.Errorf("%w; %s", errNoList, known)
	case ref == "":
		return List{}, fmt.Errorf("say which list; %s", known)
	default:
		return List{}, fmt.Errorf("several lists are called %q: pass the id from todo_lists", ref)
	}
}

func listToMCP(list List, user string) mcpList {
	out := mcpList{ID: list.ID, Title: list.Title, With: []string{}, Items: make([]mcpItem, len(list.Items))}
	for _, member := range list.Members {
		if member.UserID != user {
			out.With = append(out.With, member.Name)
		}
	}
	for i, item := range list.Items {
		out.Items[i] = mcpItem{ID: item.ID, Text: item.Text, Done: item.DoneAt != nil}
	}
	return out
}

func caller(ctx context.Context, scope string) (string, error) {
	principal, ok := mcpserver.PrincipalFromContext(ctx)
	if !ok {
		return "", mcpserver.ErrUnauthenticated
	}
	return principal.ID, mcpserver.RequireScope(principal, scope)
}

// toolError keeps internals out of what the model reads.
func toolError(err error) error {
	var invalid *ValidationError
	switch {
	case errors.As(err, &invalid):
		return invalid
	case errors.Is(err, ErrNotFound):
		return errors.New("the to-do list or item was not found")
	case errors.Is(err, errNoList):
		return err
	default:
		return fmt.Errorf("to-do lists: %w", err)
	}
}
