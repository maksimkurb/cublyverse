package food_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/maksimkurb/cublyverse/internal/features/food"
	"github.com/maksimkurb/cublyverse/internal/workspace"
	unibot "github.com/maksimkurb/cublyverse/unibot"
)

// TestVoiceBotProposal covers the service path of a bot voice message: STT
// runs, the agent answer is stored under the personal space with the chat
// screen marker, and the outcome carries the transcript and proposal.
func TestVoiceBotProposal(t *testing.T) {
	stt, chat := &fakeSTT{}, &fakeChat{}
	f := voiceFixture(t, stt, chat)
	ctx := context.Background()
	// A second space (alphabetically before «Семья») must not steal the
	// personal space chosen for a voice message sent to the bot.
	second, err := f.workspaces.Create(ctx, f.owner, workspace.AppFood, "Альтернатива")
	if err != nil {
		t.Fatalf("second space: %v", err)
	}
	if second.ID == f.space {
		t.Fatal("second space reused the first space id")
	}
	chat.Configure(voiceAnswer(t, "Добавила молоко в покупки.",
		[]food.ProposalOp{{Op: food.OpShopAdd, Week: pStr(f.monday), Name: pStr("Молоко")}}, nil))

	out, err := f.food.VoiceBot(ctx, f.owner, food.VoiceInput{Audio: []byte("ogg-opus"), Mime: "audio/ogg"})
	if err != nil {
		t.Fatalf("VoiceBot: %v", err)
	}
	if stt.Calls() != 1 {
		t.Errorf("STT calls = %d, want 1", stt.Calls())
	}
	if out.Transcript != "кончилось молоко" {
		t.Errorf("transcript = %q, want the STT text", out.Transcript)
	}
	if out.Proposal == nil {
		t.Fatal("no proposal stored")
	}
	p := out.Proposal
	if p.WorkspaceID != f.space {
		t.Errorf("workspace = %q, want personal space %q (not %q)", p.WorkspaceID, f.space, second.ID)
	}
	if p.Source != "voice" {
		t.Errorf("source = %q, want voice", p.Source)
	}
	if p.Screen == nil || *p.Screen != food.VoiceScreenChat {
		t.Errorf("screen = %v, want chat", p.Screen)
	}
	if p.Transcript == nil || *p.Transcript != "кончилось молоко" {
		t.Errorf("proposal transcript = %v", p.Transcript)
	}
	if len(p.Ops) != 1 || p.Ops[0].Op != food.OpShopAdd {
		t.Errorf("ops = %+v, want one shop.add", p.Ops)
	}
}

// TestVoiceBotNoSpace answers a clear validation message when the speaker has
// no «Покушать» space yet.
func TestVoiceBotNoSpace(t *testing.T) {
	e := newEnv(t)
	owner := e.user(t, "owner")
	svc := food.New(e.st, e.workspaces, food.WithVoice(&fakeSTT{}, &fakeChat{}))
	_, err := svc.VoiceBot(context.Background(), owner, food.VoiceInput{Audio: []byte("ogg"), Mime: "audio/ogg"})
	var verr *food.ValidationError
	if !errors.As(err, &verr) {
		t.Fatalf("err = %v, want a validation error", err)
	}
	if !strings.Contains(verr.Message, "Создайте пространство") {
		t.Errorf("message = %q, want the space hint", verr.Message)
	}
}

// voiceBotReply sends one voice event to the harness and waits for the bot
// reply. It also sends the audio bytes to verify the transport payload reaches
// the handler.
func voiceBotReply(t *testing.T, h *proposalBotHarness, remote string, audio *unibot.Audio) unibot.Message {
	t.Helper()
	h.transport.events <- unibot.Event{
		Kind:           unibot.EventMessage,
		Platform:       unibot.PlatformTelegram,
		RemoteUserID:   remote,
		ConversationID: remote,
		ReceivedAt:     time.Now(),
		Message:        &unibot.IncomingMessage{Audio: audio},
	}
	select {
	case message := <-h.transport.sent:
		return message
	case <-time.After(5 * time.Second):
		t.Fatal("the bot sent no voice reply")
		return unibot.Message{}
	}
}

// drainTyping returns the typing marks buffered so far without blocking.
func drainTyping(t *testing.T, ch <-chan bool) []bool {
	t.Helper()
	var out []bool
	for {
		select {
		case mark := <-ch:
			out = append(out, mark)
		default:
			return out
		}
	}
}

// TestVoiceBotMessageFlow covers Telegram/Matrix bot replies for a voice
// message: the answer includes the transcript and the proposal card with
// apply/reject buttons; pressing apply changes the data and reject does not.
// The bare reply and the too-large/empty-audio errors are covered as well.
func TestVoiceBotMessageFlow(t *testing.T) {
	stt, chat := &fakeSTT{}, &fakeChat{}
	f := newProposalFixture(t)
	f.food = food.New(f.st, f.workspaces,
		food.WithVoice(stt, chat),
		food.WithWebAppURL("https://cublyverse.example.com/app/"))
	stt.Configure("кончилось молоко")
	h := newProposalBotHarness(t, f.food, map[string]string{f.owner: "42", f.member: "43"})
	ctx := context.Background()

	chat.Configure(voiceAnswer(t, "Куплю молоко.",
		[]food.ProposalOp{{Op: food.OpShopAdd, Week: pStr(f.monday), Name: pStr("Молоко")}}, nil))
	message := voiceBotReply(t, h, "42", &unibot.Audio{MIMEType: "audio/ogg", Data: []byte("ogg-opus")})
	typings := drainTyping(t, h.transport.typings)
	if len(typings) < 2 || !typings[0] || typings[len(typings)-1] {
		t.Fatalf("typing marks = %v, want true then false around the voice request", typings)
	}
	for _, want := range []string{"Вы сказали: кончилось молоко", "Куплю молоко.", "Купить: — → Молоко"} {
		if !strings.Contains(message.Text, want) {
			t.Errorf("reply %q does not contain %q", message.Text, want)
		}
	}
	if len(message.Actions) != 2 || len(message.Actions[0]) != 2 {
		t.Fatalf("actions = %+v, want apply/reject row and open row", message.Actions)
	}
	apply, reject := message.Actions[0][0], message.Actions[0][1]
	if apply.ID != food.ActionFoodApply || reject.ID != food.ActionFoodReject {
		t.Fatalf("actions = %+v/%+v, want food.apply/food.reject", apply, reject)
	}
	for _, action := range []unibot.Action{apply, reject} {
		if action.Payload == "" || string(action.PrincipalID) != f.owner || action.TTL != food.ProposalBotTTL {
			t.Errorf("action %q = %+v, want payload/author/ttl", action.ID, action)
		}
	}
	if open := message.Actions[1][0]; open.ID != food.ActionFoodOpen || open.Kind != unibot.ActionOpenApp {
		t.Errorf("open action = %+v, want the WebApp button", open)
	}
	record := h.press(t, "42", food.ActionFoodApply, apply.Payload)
	if record.text != "Применено ✅" {
		t.Fatalf("apply ack = %+v, want «Применено ✅»", record)
	}
	got, err := f.food.GetProposal(ctx, f.owner, f.space, apply.Payload)
	if err != nil {
		t.Fatalf("get applied proposal: %v", err)
	}
	if got.Status != "applied" {
		t.Fatalf("status = %s, want applied", got.Status)
	}
	// Applying writes the shopping line, so the apply really changed data.
	list, err := f.food.ShoppingList(ctx, f.owner, f.space, f.monday)
	if err != nil {
		t.Fatalf("shopping list: %v", err)
	}
	found := false
	for _, line := range list.Lines {
		if line.Name == "Молоко" {
			found = true
		}
	}
	if !found {
		t.Error("applied voice proposal did not add the shopping line")
	}

	chat.Configure(voiceAnswer(t, "Не буду.",
		[]food.ProposalOp{{Op: food.OpShopAdd, Week: pStr(f.monday), Name: pStr("Кефир")}}, nil))
	second := voiceBotReply(t, h, "42", &unibot.Audio{MIMEType: "audio/ogg", Data: []byte("ogg-opus")})
	reject2 := second.Actions[0][1]
	if record := h.press(t, "42", food.ActionFoodReject, reject2.Payload); record.text != "Отклонено" {
		t.Fatalf("reject ack = %+v, want «Отклонено»", record)
	}
	got, err = f.food.GetProposal(ctx, f.owner, f.space, reject2.Payload)
	if err != nil {
		t.Fatalf("get rejected proposal: %v", err)
	}
	if got.Status != "rejected" {
		t.Fatalf("status = %s, want rejected", got.Status)
	}

	t.Run("bare reply has no buttons", func(t *testing.T) {
		chat.Configure(voiceReplyOnly(t, "Поняла, ничего менять не надо."))
		message := voiceBotReply(t, h, "42", &unibot.Audio{MIMEType: "audio/ogg", Data: []byte("ogg-opus")})
		if len(message.Actions) != 0 {
			t.Errorf("actions = %+v, want none for a bare reply", message.Actions)
		}
		for _, want := range []string{"Вы сказали: кончилось молоко", "ничего менять не надо"} {
			if !strings.Contains(message.Text, want) {
				t.Errorf("bare reply %q does not contain %q", message.Text, want)
			}
		}
	})
	t.Run("too large audio", func(t *testing.T) {
		message := voiceBotReply(t, h, "42", &unibot.Audio{TooLarge: true})
		if !strings.Contains(message.Text, "слишком длинное") || len(message.Actions) != 0 {
			t.Fatalf("reply = %q, want the too-long hint", message.Text)
		}
	})
	t.Run("download failed", func(t *testing.T) {
		message := voiceBotReply(t, h, "42", &unibot.Audio{MIMEType: "audio/ogg"})
		if !strings.Contains(message.Text, "Не удалось получить") || len(message.Actions) != 0 {
			t.Fatalf("reply = %q, want the download hint", message.Text)
		}
	})
	t.Run("stt failure", func(t *testing.T) {
		stt.err = errors.New("stt down")
		message := voiceBotReply(t, h, "42", &unibot.Audio{MIMEType: "audio/ogg", Data: []byte("ogg-opus")})
		if !strings.Contains(message.Text, "Не удалось распознать") || len(message.Actions) != 0 {
			t.Fatalf("reply = %q, want the STT hint", message.Text)
		}
	})
}
