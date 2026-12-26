-- name: CreateTodoList :one
INSERT INTO todo_lists (owner_id, title)
VALUES ($1, $2)
RETURNING *;

-- name: CountOwnedTodoLists :one
SELECT count(*) FROM todo_lists
WHERE owner_id = $1;

-- name: ListTodoLists :many
SELECT l.* FROM todo_lists l
JOIN todo_list_members m ON m.list_id = l.id
WHERE m.user_id = $1
ORDER BY l.created_at, l.id;

-- name: GetTodoList :one
-- Membership is part of the lookup: a foreign list looks like an unknown one.
SELECT l.* FROM todo_lists l
JOIN todo_list_members m ON m.list_id = l.id
WHERE l.id = sqlc.arg(id)::uuid
  AND m.user_id = sqlc.arg(user_id)::uuid;

-- name: LockTodoList :one
-- GetTodoList that also serialises changes of the list, so the item limit and
-- the set of people hold under concurrent requests.
SELECT l.* FROM todo_lists l
JOIN todo_list_members m ON m.list_id = l.id
WHERE l.id = sqlc.arg(id)::uuid
  AND m.user_id = sqlc.arg(user_id)::uuid
FOR NO KEY UPDATE OF l;

-- name: RenameTodoList :exec
UPDATE todo_lists
SET title      = $2,
    updated_at = now()
WHERE id = $1;

-- name: DeleteTodoList :execrows
-- Only the owner deletes a list.
DELETE FROM todo_lists
WHERE id = $1
  AND owner_id = $2;

-- name: AddTodoListMember :execrows
-- Affects no rows when the user already has access.
INSERT INTO todo_list_members (list_id, user_id)
VALUES ($1, $2)
ON CONFLICT DO NOTHING;

-- name: RemoveTodoListMember :execrows
DELETE FROM todo_list_members
WHERE list_id = $1
  AND user_id = $2;

-- name: KeepTodoListMembers :exec
-- Takes the access away from everybody who is not in user_ids.
DELETE FROM todo_list_members
WHERE list_id = sqlc.arg(list_id)::uuid
  AND user_id <> ALL (sqlc.arg(user_ids)::uuid[]);

-- name: CountUsersByIDs :one
SELECT count(*) FROM users
WHERE id = ANY (sqlc.arg(user_ids)::uuid[]);

-- name: ListTodoListMembers :many
SELECT m.list_id, u.id, u.email, u.display_name
FROM todo_list_members m
JOIN todo_lists l ON l.id = m.list_id
JOIN users u ON u.id = m.user_id
WHERE m.list_id = ANY (sqlc.arg(list_ids)::uuid[])
ORDER BY m.list_id, (u.id = l.owner_id) DESC, m.created_at, u.id;

-- name: ListTodoPeople :many
-- Everybody a list can be shared with: users who have signed in at least once,
-- except the caller.
SELECT u.id, u.email, u.display_name
FROM users u
WHERE u.id <> sqlc.arg(user_id)::uuid
  AND (
        sqlc.arg(query)::text = ''
        OR u.display_name ILIKE '%' || sqlc.arg(query) || '%'
        OR u.email ILIKE '%' || sqlc.arg(query) || '%'
      )
ORDER BY u.display_name NULLS LAST, u.email NULLS LAST, u.id
LIMIT 50;

-- name: ListTodoItems :many
SELECT * FROM todo_items
WHERE list_id = ANY (sqlc.arg(list_ids)::uuid[])
ORDER BY created_at, id;

-- name: CountTodoItems :one
SELECT count(*) FROM todo_items
WHERE list_id = $1;

-- name: CreateTodoItem :exec
-- clock_timestamp() keeps the order of several items added in one transaction.
INSERT INTO todo_items (list_id, text, created_by, created_at)
VALUES ($1, $2, $3, clock_timestamp());

-- name: UpdateTodoItem :execrows
-- Changes only what is given. Marking a done item again keeps who did it first.
UPDATE todo_items
SET text    = COALESCE(sqlc.narg(text)::text, text),
    done_at = CASE
        WHEN sqlc.narg(done)::boolean IS NULL THEN done_at
        WHEN sqlc.narg(done)::boolean THEN COALESCE(done_at, now())
    END,
    done_by = CASE
        WHEN sqlc.narg(done)::boolean IS NULL OR (sqlc.narg(done)::boolean AND done_at IS NOT NULL) THEN done_by
        WHEN sqlc.narg(done)::boolean THEN sqlc.arg(user_id)::uuid
    END
WHERE id = sqlc.arg(id)::uuid
  AND list_id = sqlc.arg(list_id)::uuid;

-- name: DeleteTodoItem :execrows
DELETE FROM todo_items
WHERE id = $1
  AND list_id = $2;

-- name: DeleteDoneTodoItems :exec
DELETE FROM todo_items
WHERE list_id = $1
  AND done_at IS NOT NULL;
