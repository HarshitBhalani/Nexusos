package mailer

import (
	"fmt"
	"strings"
)

// Template keys. Job payloads carry a key plus data, never pre-rendered text,
// so wording can change without touching producers.
const (
	TplRegistrationCode   = "registration_code"
	TplRegistrationExists = "registration_exists"
	TplPasswordResetCode  = "password_reset_code"
	TplPasswordChanged    = "password_changed"
	TplSessionRevoked     = "session_revoked_reuse"
	TplTeamInvitation     = "team_invitation"
)

// Render builds the message for a template. Unknown templates are an error.
func Render(template, to string, data map[string]string) (Message, error) {
	name := data["name"]
	if name == "" {
		name = "there"
	}
	var subject, body string
	switch template {
	case TplRegistrationCode:
		subject = "Your NexusOS verification code"
		body = fmt.Sprintf("Hi %s,\n\nYour verification code is: %s\n\nIt expires in %s minutes. "+
			"If you didn't try to create a NexusOS account, you can ignore this email.\n", name, data["code"], data["minutes"])
	case TplRegistrationExists:
		subject = "You already have a NexusOS account"
		body = fmt.Sprintf("Hi %s,\n\nSomeone tried to register with this email address, but it already has a "+
			"NexusOS account. Sign in instead, or reset your password if you've forgotten it.\n\n"+
			"If this wasn't you, no action is needed.\n", name)
	case TplPasswordResetCode:
		subject = "Reset your NexusOS password"
		body = fmt.Sprintf("Hi %s,\n\nYour password reset code is: %s\n\nIt expires in %s minutes. "+
			"If you didn't ask to reset your password, you can ignore this email.\n", name, data["code"], data["minutes"])
	case TplPasswordChanged:
		subject = "Your NexusOS password was changed"
		body = fmt.Sprintf("Hi %s,\n\nThe password for your NexusOS account was just changed and other "+
			"devices were signed out. If this wasn't you, reset your password immediately.\n", name)
	case TplSessionRevoked:
		subject = "We signed out a NexusOS session for your safety"
		body = fmt.Sprintf("Hi %s,\n\nWe detected an old sign-in token being reused, which can mean it was "+
			"copied from your device. We signed that session out. If you didn't expect this, change your password.\n", name)
	case TplTeamInvitation:
		subject = fmt.Sprintf("%s invited you to %s on NexusOS", data["inviter"], data["business"])
		body = fmt.Sprintf("Hi,\n\n%s has invited you to join %s on NexusOS.\n\nAccept the invitation: %s\n\n"+
			"The link expires in %s days. If you weren't expecting this, you can ignore this email.\n",
			data["inviter"], data["business"], data["link"], data["days"])
	default:
		return Message{}, fmt.Errorf("unknown email template %q", template)
	}
	if strings.TrimSpace(to) == "" {
		return Message{}, fmt.Errorf("template %q: empty recipient", template)
	}
	return Message{To: to, Subject: subject, Text: body + "\n— NexusOS\n"}, nil
}
