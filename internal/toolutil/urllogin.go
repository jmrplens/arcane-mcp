// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil

import "regexp"

// urlOpening is where a URL with an authority opens: a scheme and "//", or a
// scheme-relative "//" at the start of the string or after a space, quote,
// bracket, "=", "," or ";".
const urlOpening = `(^|[\s"'(<\[=,;]|[A-Za-z][A-Za-z0-9+.\-]*:)//`

// urlLogin finds the login (the userinfo) of a URL anywhere in a string. It
// is either
//   - a user, ":" and a password, up to the last "@" before whitespace, so a
//     password with an unencoded "/", "?", "#" or "@" goes whole (at the
//     price of over-stripping "https://host:8080/x?mail=a@b" to "https://b"),
//     or
//   - anything up to the last "@" before the authority ends ("/", "?", "#",
//     whitespace), as in https://token@host.
//
// git@host:repo, mailto:a@b, https://host/@scope/pkg and ?email=a@b have no
// login and are left alone. Scheme-less DSNs (user:pass@tcp(host)/db) are
// not URLs and are not recognized. Neither is a password with an unencoded
// space, nor the login of a URL without "//" (https:/user:pass@host).
var urlLogin = regexp.MustCompile(urlOpening + `(?:[^\s/?#@:]*:\S*|[^\s/?#]*)@`)

// doubtfulLogin finds a URL whose last "@" comes after a "/", "?" or "#":
// that "@" ends a password with such a character in it, or it stands in the
// path of https://host:port/a@b, and nothing here can tell which.
var doubtfulLogin = regexp.MustCompile(urlOpening + `[^\s/?#@:]*:[^\s/?#]*[/?#]\S*@\S*`)

// StripURLLogins removes the login of every URL in s: no part of a password
// survives, but what follows a doubtful "@" (urlLogin) is then shown as the
// URL's host. It is for data that Arcane answers. A text that says where a
// call goes uses hideURLLogins.
func StripURLLogins(s string) string { return urlLogin.ReplaceAllString(s, "$1//") }

// hideURLLogins is StripURLLogins for what the caller sent, which the user
// may be asked to approve: a doubtful URL is hidden after its "//", since
// https://evil.example:443/x@good.example would otherwise be shown as
// https://good.example.
func hideURLLogins(s string) string {
	return StripURLLogins(doubtfulLogin.ReplaceAllString(s, "$1//"+hiddenValue))
}
