package httpadapter

import (
	"encoding/json"
	"errors"
	"regexp"
	"slices"
	"strings"

	"github.com/ReidMason/plex-ani-sync/internal/mediasource"
	"github.com/ReidMason/plex-ani-sync/internal/webhooks"
)

// WebhookReaders has one for each kind of server that sends messages.
func WebhookReaders() map[mediasource.Kind]webhooks.Reader {
	return map[mediasource.Kind]webhooks.Reader{
		mediasource.KindPlex:     readPlexWebhook,
		mediasource.KindJellyfin: readJellyfinWebhook,
	}
}

var (
	errWebhookUnreadable = errors.New("no readable JSON object")
	errWebhookNoServer   = errors.New("no server ID")
)

// plexOwnerAccountID is what third parties say a server calls its owner.
const plexOwnerAccountID = "1"

// readPlexWebhook follows docs/research/plex-webhooks.md, much of which is unconfirmed.
func readPlexWebhook(body []byte) (webhooks.Report, error) {
	message, err := parseWebhook(body)
	if err != nil {
		return webhooks.Report{}, err
	}
	event, item := message.text("event"), message.object("Metadata")
	out := webhooks.Report{ServerID: message.object("Server").id("uuid"), ServerField: "Server.uuid", EventName: loggable(event), Fields: message.names()}
	switch account := message.object("Account").id("id"); account {
	case "", "0":
	case plexOwnerAccountID:
		out.Person, out.PersonField = webhooks.Person{IsServerOwner: true}, "Account.id as the server's owner"
	default:
		out.Person, out.PersonField = webhooks.Person{ID: account}, "Account.id as a plex.tv ID"
	}
	if event == "media.scrobble" && item.text("type") == "episode" {
		out.Event, out.SaysPlayed = webhooks.FinishedPlay, true
		out.ItemID, out.ShowID = item.id("ratingKey"), item.id("grandparentRatingKey")
	}
	return checkedReport(out)
}

func readJellyfinWebhook(body []byte) (webhooks.Report, error) {
	message, err := parseWebhook(body)
	if err != nil {
		return webhooks.Report{}, err
	}
	kind, reason := message.text("NotificationType"), message.text("SaveReason")
	out := webhooks.Report{
		ServerID: message.jellyfinID("ServerId"), ServerField: "ServerId",
		EventName: loggable(strings.Trim(kind+"."+reason, ".")), Fields: message.names(),
	}
	if user := message.jellyfinID("UserId"); user != "" {
		out.Person, out.PersonField = webhooks.Person{ID: user}, "UserId"
	}
	if kind == "UserDataSaved" && message.text("ItemType") == "Episode" {
		played, known := message.boolean("Played")
		out.Event = jellyfinEvent(reason, played)
		if out.Event != "" {
			out.SaysPlayed = played
			out.ItemID, out.ShowID = message.jellyfinID("ItemId"), message.jellyfinID("SeriesId")
		}
		if !known {
			out.Problem = "no played state"
		}
	}
	return checkedReport(out)
}

func jellyfinEvent(saveReason string, played bool) webhooks.Event {
	switch saveReason {
	case "PlaybackFinished":
		// It means that playback stopped, at any point.
		if played {
			return webhooks.FinishedPlay
		}
	case "TogglePlayed", "UpdateUserData":
		return webhooks.PlayedStateChanged
	}
	return ""
}

func checkedReport(r webhooks.Report) (webhooks.Report, error) {
	if r.ServerID == "" {
		return r, errWebhookNoServer
	}
	if r.Event != "" && r.ItemID == "" {
		r.Problem = "no item ID"
	}
	return r, nil
}

const (
	maxWebhookIDLength = 128
	maxLoggedFields    = 100
)

// webhookFields reads only what it is asked for, so that an unexpected type in any other field does no harm.
type webhookFields map[string]json.RawMessage

func parseWebhook(body []byte) (webhookFields, error) {
	var fields webhookFields
	if json.Unmarshal(body, &fields) != nil || fields == nil {
		return nil, errWebhookUnreadable
	}
	return fields, nil
}

func (f webhookFields) object(name string) webhookFields {
	var out webhookFields
	if json.Unmarshal(f[name], &out) != nil {
		return nil
	}
	return out
}

func (f webhookFields) text(name string) string {
	var out string
	if json.Unmarshal(f[name], &out) != nil {
		return ""
	}
	return out
}

func (f webhookFields) boolean(name string) (value, known bool) {
	var out *bool
	if json.Unmarshal(f[name], &out) != nil || out == nil {
		return false, false
	}
	return *out, true
}

// id accepts a string or a number.
func (f webhookFields) id(name string) string {
	out := f.text(name)
	var number json.Number
	if out == "" && json.Unmarshal(f[name], &number) == nil {
		out = number.String()
	}
	if len(out) > maxWebhookIDLength {
		return ""
	}
	return out
}

// Jellyfin writes its IDs with dashes in a template, and without them everywhere else.
func (f webhookFields) jellyfinID(name string) string {
	return strings.ToLower(strings.ReplaceAll(f.id(name), "-", ""))
}

// names also has those one level down, such as "Account.id".
func (f webhookFields) names() []string {
	var out []string
	for name := range f {
		out = append(out, loggable(name))
		for inner := range f.object(name) {
			out = append(out, loggable(name)+"."+loggable(inner))
		}
	}
	slices.Sort(out)
	out = slices.Compact(out)
	return out[:min(len(out), maxLoggedFields)]
}

// Too short for the secret of an address, which is the one thing a sender certainly knows.
var loggableName = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_.]{0,39}$`)

func loggable(name string) string {
	if !loggableName.MatchString(name) {
		return "unrecognised"
	}
	return name
}
