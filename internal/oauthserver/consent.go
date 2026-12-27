package oauthserver

import (
	"net/url"
	"slices"
	"strings"

	"github.com/maksimkurb/cublyverse/internal/auth"
)

// The consent page grants nothing by itself: a client usually asks for every
// scope the server knows, so the person chooses the access section by section.

// scopeSection is one section of the app on the consent page.
type scopeSection struct {
	key, title, note string
	read, write      string
	writeLabel       string
}

var scopeSections = []scopeSection{
	{key: "reminders", title: "Напоминания и списки дел", read: auth.ScopeRemindersRead, write: auth.ScopeRemindersWrite},
	{key: "craft", title: "Склад", note: "Запасы, каталог, закупки и проекты.", read: auth.ScopeCraftRead, write: auth.ScopeCraftWrite},
	{key: "food", title: "Покушать", note: "План, рецепты, продукты и покупки. Предложения вступают в силу, только когда вы их примете.", read: auth.ScopeFoodRead, write: auth.ScopeFoodPropose, writeLabel: "Чтение и предложения"},
	{key: "health", title: "Здоровье", note: "Медицинские данные: ваш дневник давления, сахара и веса.", read: auth.ScopeHealthRead, write: auth.ScopeHealthWrite},
}

// consentSection is a section as the page draws it: one choice out of Options.
type consentSection struct {
	Field, Title, Note string
	Options            []consentOption
}

// consentOption is a level of access; Value holds its scopes, empty for none.
type consentOption struct{ Value, Label string }

// offeredScopes is what the person may grant: the known scopes the client asked
// for, or all of them when it did not say.
func offeredScopes(requested string) []string {
	if strings.TrimSpace(requested) == "" {
		return auth.ScopeNames()
	}
	return grantedScopes(requested)
}

// consentSections lists the sections the offered scopes belong to.
func consentSections(offered []string) []consentSection {
	var out []consentSection
	for _, section := range scopeSections {
		read, write := slices.Contains(offered, section.read), slices.Contains(offered, section.write)
		if !read && !write {
			continue
		}
		options := []consentOption{{Label: "Нет доступа"}}
		if read {
			options = append(options, consentOption{Value: section.read, Label: "Только чтение"})
		}
		if write {
			option := consentOption{Value: section.write, Label: "Только изменение"}
			if read {
				option = consentOption{Value: section.read + " " + section.write, Label: "Чтение и изменение"}
				if section.writeLabel != "" {
					option.Label = section.writeLabel
				}
			}
			options = append(options, option)
		}
		out = append(out, consentSection{Field: "access_" + section.key, Title: section.title, Note: section.note, Options: options})
	}
	return out
}

// chosenScopes reads the choice from the form. A value that was not on the page
// grants nothing. ok is false when there was a choice and nothing was chosen.
func chosenScopes(offered []string, form url.Values) (scopes []string, ok bool) {
	sections := consentSections(offered)
	chosen := map[string]bool{}
	for _, section := range sections {
		value := form.Get(section.Field)
		for _, option := range section.Options {
			if option.Value != "" && option.Value == value {
				for _, scope := range strings.Fields(value) {
					chosen[scope] = true
				}
			}
		}
	}
	if len(chosen) == 0 && len(sections) > 0 {
		return nil, false
	}
	// Any access includes the name of the user.
	chosen[auth.ScopeProfileRead] = true
	for _, scope := range auth.ScopeNames() {
		if chosen[scope] {
			scopes = append(scopes, scope)
		}
	}
	return scopes, true
}
