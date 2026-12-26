package workspace

type Error struct {
	Status int
	Code   string
}

func (e *Error) Error() string { return e.Code }

var (
	ErrWorkspaceNotFound      = &Error{404, "workspace_not_found"}
	ErrInsufficientRole       = &Error{403, "insufficient_role"}
	ErrLastOwner              = &Error{409, "last_owner"}
	ErrInvalidName            = &Error{400, "invalid_name"}
	ErrInvalidDescription     = &Error{400, "invalid_description"}
	ErrInvalidRequest         = &Error{400, "invalid_request"}
	ErrInvalidRole            = &Error{400, "invalid_role"}
	ErrInvalidUsername        = &Error{400, "invalid_username"}
	ErrInvalidPagination      = &Error{400, "invalid_pagination"}
	ErrConfirmationMismatch   = &Error{400, "confirmation_mismatch"}
	ErrUserNotFound           = &Error{404, "user_not_found"}
	ErrAlreadyMember          = &Error{409, "already_member"}
	ErrMemberNotFound         = &Error{404, "member_not_found"}
	ErrRepositoryNotFound     = &Error{404, "repository_not_found"}
	ErrRepositoryInaccessible = &Error{403, "repository_not_accessible"}
	ErrSlugUnavailable        = &Error{409, "slug_unavailable"}
)
