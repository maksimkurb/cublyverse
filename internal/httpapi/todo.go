package httpapi

import (
	"context"
	"errors"

	"github.com/maksimkurb/cublyverse/internal/features/todo"
	"github.com/maksimkurb/cublyverse/internal/httpapi/gen"
)

// User-facing messages of the to-do list endpoints.
const (
	msgTodoNotFound = "Список или дело не найдены"
	msgTodoOwner    = "Это ваш список: его можно только удалить"
)

// ListTodoLists implements GET /api/v1/todo-lists.
func (h *handlers) ListTodoLists(ctx context.Context, _ gen.ListTodoListsRequestObject) (gen.ListTodoListsResponseObject, error) {
	principal, ok := h.principalID(ctx)
	if !ok {
		return gen.ListTodoLists401JSONResponse{UnauthorizedJSONResponse: todoUnauthorized()}, nil
	}
	lists, err := h.deps.Todo.Lists(ctx, principal)
	if err != nil {
		return nil, err
	}
	out := make(gen.ListTodoLists200JSONResponse, 0, len(lists))
	for _, list := range lists {
		out = append(out, todoListToAPI(list))
	}
	return out, nil
}

// ListTodoPeople implements GET /api/v1/todo-lists/people.
func (h *handlers) ListTodoPeople(ctx context.Context, request gen.ListTodoPeopleRequestObject) (gen.ListTodoPeopleResponseObject, error) {
	principal, ok := h.principalID(ctx)
	if !ok {
		return gen.ListTodoPeople401JSONResponse{UnauthorizedJSONResponse: todoUnauthorized()}, nil
	}
	query := ""
	if request.Params.Query != nil {
		query = *request.Params.Query
	}
	people, err := h.deps.Todo.People(ctx, principal, query)
	if err != nil {
		return nil, err
	}
	out := make(gen.ListTodoPeople200JSONResponse, 0, len(people))
	for _, person := range people {
		out = append(out, candidateToAPI(person))
	}
	return out, nil
}

// CreateTodoList implements POST /api/v1/todo-lists.
func (h *handlers) CreateTodoList(ctx context.Context, request gen.CreateTodoListRequestObject) (gen.CreateTodoListResponseObject, error) {
	principal, ok := h.principalID(ctx)
	if !ok {
		return gen.CreateTodoList401JSONResponse{UnauthorizedJSONResponse: todoUnauthorized()}, nil
	}
	if request.Body == nil {
		return gen.CreateTodoList400JSONResponse(errorPayload(codeBadRequest, msgBadRequest)), nil
	}
	list, err := h.deps.Todo.Create(ctx, principal, request.Body.Title)
	var invalid *todo.ValidationError
	switch {
	case err == nil:
		return gen.CreateTodoList201JSONResponse(todoListToAPI(list)), nil
	case errors.As(err, &invalid):
		return gen.CreateTodoList400JSONResponse(errorPayload(codeBadRequest, invalid.Message)), nil
	}
	return nil, err
}

// RenameTodoList implements PATCH /api/v1/todo-lists/{id}.
func (h *handlers) RenameTodoList(ctx context.Context, request gen.RenameTodoListRequestObject) (gen.RenameTodoListResponseObject, error) {
	principal, ok := h.principalID(ctx)
	if !ok {
		return gen.RenameTodoList401JSONResponse{UnauthorizedJSONResponse: todoUnauthorized()}, nil
	}
	if request.Body == nil {
		return gen.RenameTodoList400JSONResponse(errorPayload(codeBadRequest, msgBadRequest)), nil
	}
	list, err := h.deps.Todo.Rename(ctx, principal, request.Id, request.Body.Title)
	var invalid *todo.ValidationError
	switch {
	case err == nil:
		return gen.RenameTodoList200JSONResponse(todoListToAPI(list)), nil
	case errors.As(err, &invalid):
		return gen.RenameTodoList400JSONResponse(errorPayload(codeBadRequest, invalid.Message)), nil
	case errors.Is(err, todo.ErrNotFound):
		return gen.RenameTodoList404JSONResponse{NotFoundJSONResponse: todoNotFound()}, nil
	}
	return nil, err
}

// DeleteTodoList implements DELETE /api/v1/todo-lists/{id}.
func (h *handlers) DeleteTodoList(ctx context.Context, request gen.DeleteTodoListRequestObject) (gen.DeleteTodoListResponseObject, error) {
	principal, ok := h.principalID(ctx)
	if !ok {
		return gen.DeleteTodoList401JSONResponse{UnauthorizedJSONResponse: todoUnauthorized()}, nil
	}
	err := h.deps.Todo.Delete(ctx, principal, request.Id)
	switch {
	case err == nil:
		return gen.DeleteTodoList204Response{}, nil
	case errors.Is(err, todo.ErrNotFound):
		return gen.DeleteTodoList404JSONResponse{NotFoundJSONResponse: todoNotFound()}, nil
	}
	return nil, err
}

// ShareTodoList implements PUT /api/v1/todo-lists/{id}/members.
func (h *handlers) ShareTodoList(ctx context.Context, request gen.ShareTodoListRequestObject) (gen.ShareTodoListResponseObject, error) {
	principal, ok := h.principalID(ctx)
	if !ok {
		return gen.ShareTodoList401JSONResponse{UnauthorizedJSONResponse: todoUnauthorized()}, nil
	}
	if request.Body == nil {
		return gen.ShareTodoList400JSONResponse(errorPayload(codeBadRequest, msgBadRequest)), nil
	}
	result, err := h.deps.Todo.Share(ctx, principal, request.Id, request.Body.UserIds)
	var invalid *todo.ValidationError
	switch {
	case err == nil:
		return gen.ShareTodoList200JSONResponse{
			List: todoListToAPI(result.List), Notified: result.Notified, Unreached: result.Unreached,
		}, nil
	case errors.As(err, &invalid):
		return gen.ShareTodoList400JSONResponse(errorPayload(codeBadRequest, invalid.Message)), nil
	case errors.Is(err, todo.ErrNotFound):
		return gen.ShareTodoList404JSONResponse{NotFoundJSONResponse: todoNotFound()}, nil
	}
	return nil, err
}

// LeaveTodoList implements POST /api/v1/todo-lists/{id}/leave.
func (h *handlers) LeaveTodoList(ctx context.Context, request gen.LeaveTodoListRequestObject) (gen.LeaveTodoListResponseObject, error) {
	principal, ok := h.principalID(ctx)
	if !ok {
		return gen.LeaveTodoList401JSONResponse{UnauthorizedJSONResponse: todoUnauthorized()}, nil
	}
	err := h.deps.Todo.Leave(ctx, principal, request.Id)
	switch {
	case err == nil:
		return gen.LeaveTodoList204Response{}, nil
	case errors.Is(err, todo.ErrOwner):
		return gen.LeaveTodoList409JSONResponse(errorPayload(codeConflict, msgTodoOwner)), nil
	case errors.Is(err, todo.ErrNotFound):
		return gen.LeaveTodoList404JSONResponse{NotFoundJSONResponse: todoNotFound()}, nil
	}
	return nil, err
}

// ClearDoneTodoItems implements POST /api/v1/todo-lists/{id}/clear-done.
func (h *handlers) ClearDoneTodoItems(ctx context.Context, request gen.ClearDoneTodoItemsRequestObject) (gen.ClearDoneTodoItemsResponseObject, error) {
	principal, ok := h.principalID(ctx)
	if !ok {
		return gen.ClearDoneTodoItems401JSONResponse{UnauthorizedJSONResponse: todoUnauthorized()}, nil
	}
	list, err := h.deps.Todo.ClearDone(ctx, principal, request.Id)
	switch {
	case err == nil:
		return gen.ClearDoneTodoItems200JSONResponse(todoListToAPI(list)), nil
	case errors.Is(err, todo.ErrNotFound):
		return gen.ClearDoneTodoItems404JSONResponse{NotFoundJSONResponse: todoNotFound()}, nil
	}
	return nil, err
}

// AddTodoItem implements POST /api/v1/todo-lists/{id}/items.
func (h *handlers) AddTodoItem(ctx context.Context, request gen.AddTodoItemRequestObject) (gen.AddTodoItemResponseObject, error) {
	principal, ok := h.principalID(ctx)
	if !ok {
		return gen.AddTodoItem401JSONResponse{UnauthorizedJSONResponse: todoUnauthorized()}, nil
	}
	if request.Body == nil {
		return gen.AddTodoItem400JSONResponse(errorPayload(codeBadRequest, msgBadRequest)), nil
	}
	list, err := h.deps.Todo.AddItem(ctx, principal, request.Id, request.Body.Text)
	var invalid *todo.ValidationError
	switch {
	case err == nil:
		return gen.AddTodoItem201JSONResponse(todoListToAPI(list)), nil
	case errors.As(err, &invalid):
		return gen.AddTodoItem400JSONResponse(errorPayload(codeBadRequest, invalid.Message)), nil
	case errors.Is(err, todo.ErrNotFound):
		return gen.AddTodoItem404JSONResponse{NotFoundJSONResponse: todoNotFound()}, nil
	}
	return nil, err
}

// UpdateTodoItem implements PATCH /api/v1/todo-lists/{id}/items/{item_id}.
func (h *handlers) UpdateTodoItem(ctx context.Context, request gen.UpdateTodoItemRequestObject) (gen.UpdateTodoItemResponseObject, error) {
	principal, ok := h.principalID(ctx)
	if !ok {
		return gen.UpdateTodoItem401JSONResponse{UnauthorizedJSONResponse: todoUnauthorized()}, nil
	}
	if request.Body == nil {
		return gen.UpdateTodoItem400JSONResponse(errorPayload(codeBadRequest, msgBadRequest)), nil
	}
	list, err := h.deps.Todo.UpdateItem(ctx, principal, request.Id, request.ItemId, todo.ItemPatch{
		Text: request.Body.Text, Done: request.Body.Done,
	})
	var invalid *todo.ValidationError
	switch {
	case err == nil:
		return gen.UpdateTodoItem200JSONResponse(todoListToAPI(list)), nil
	case errors.As(err, &invalid):
		return gen.UpdateTodoItem400JSONResponse(errorPayload(codeBadRequest, invalid.Message)), nil
	case errors.Is(err, todo.ErrNotFound):
		return gen.UpdateTodoItem404JSONResponse{NotFoundJSONResponse: todoNotFound()}, nil
	}
	return nil, err
}

// DeleteTodoItem implements DELETE /api/v1/todo-lists/{id}/items/{item_id}.
func (h *handlers) DeleteTodoItem(ctx context.Context, request gen.DeleteTodoItemRequestObject) (gen.DeleteTodoItemResponseObject, error) {
	principal, ok := h.principalID(ctx)
	if !ok {
		return gen.DeleteTodoItem401JSONResponse{UnauthorizedJSONResponse: todoUnauthorized()}, nil
	}
	list, err := h.deps.Todo.DeleteItem(ctx, principal, request.Id, request.ItemId)
	switch {
	case err == nil:
		return gen.DeleteTodoItem200JSONResponse(todoListToAPI(list)), nil
	case errors.Is(err, todo.ErrNotFound):
		return gen.DeleteTodoItem404JSONResponse{NotFoundJSONResponse: todoNotFound()}, nil
	}
	return nil, err
}

func todoUnauthorized() gen.UnauthorizedJSONResponse {
	return gen.UnauthorizedJSONResponse(errorPayload(codeUnauthorized, msgLoginRequired))
}

func todoNotFound() gen.NotFoundJSONResponse {
	return gen.NotFoundJSONResponse(errorPayload(codeNotFound, msgTodoNotFound))
}

func todoListToAPI(list todo.List) gen.TodoList {
	out := gen.TodoList{
		Id: list.ID, Title: list.Title, IsOwner: list.IsOwner, CreatedAt: list.CreatedAt,
		Members: make([]gen.TodoMember, 0, len(list.Members)),
		Items:   make([]gen.TodoItem, 0, len(list.Items)),
	}
	for _, member := range list.Members {
		out.Members = append(out.Members, gen.TodoMember{
			UserId: member.UserID, DisplayName: member.Name, AvatarUrl: member.AvatarURL,
		})
	}
	for _, item := range list.Items {
		row := gen.TodoItem{Id: item.ID, Text: item.Text, Done: item.DoneAt != nil, DoneAt: item.DoneAt}
		if item.DoneBy != "" {
			doneBy := item.DoneBy
			row.DoneBy = &doneBy
		}
		out.Items = append(out.Items, row)
	}
	return out
}
