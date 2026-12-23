// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"fmt"
	"slices"
	"strings"
)

// Question forms (PROTOCOL 61): one question message that carries several questions, each with its own answers,
// answered together in one send. An agent with several open questions asks them in one form instead of one at a
// time, so the user isn't interrupted by a card per question.
//
// Apps that don't know forms (older Android and iPhone apps, notification actions, the call screen) see an ordinary
// question: the form's title, the first question's answers, and a body that names the first question, lists the
// others and says where to answer them all. Their one answer answers the first question and closes the form; the
// others come back to the agent as not answered. That keeps every old app usable without letting it answer
// questions it never showed.

const (
	agentMaxQuestions = 8
	agentQuestionMax  = 200     // a form question: one short line, like a title
	agentFormDetails  = 1 << 10 // each question's own details
)

// AgentQuestion is one question of a form.
type AgentQuestion struct {
	Question  string   `json:"question"`
	Details   string   `json:"details,omitempty"` // Markdown
	Options   []string `json:"options,omitempty"`
	AllowText bool     `json:"allowText,omitempty"`
}

// agentQuestionIn is a form question as an agent posts it: allowText absent = a typed answer is allowed.
type agentQuestionIn struct {
	Question  string   `json:"question"`
	Details   string   `json:"details"`
	Options   []string `json:"options"`
	AllowText *bool    `json:"allowText"`
}

// cleanOptions: the answer buttons, cut and without repeats, at most agentMaxOptions.
func cleanOptions(in []string) []string {
	var out []string
	for _, o := range in {
		if o = cleanText(o, 60); o != "" && !slices.Contains(out, o) && len(out) < agentMaxOptions {
			out = append(out, o)
		}
	}
	return out
}

// agentFormOf checks and cleans a form's questions; none = an ordinary question.
func agentFormOf(in []agentQuestionIn) ([]AgentQuestion, error) {
	if len(in) > agentMaxQuestions {
		return nil, fmt.Errorf("at most %d questions in one form", agentMaxQuestions)
	}
	out := make([]AgentQuestion, 0, len(in))
	for i, q := range in {
		c := AgentQuestion{Question: cleanText(strings.Join(strings.Fields(q.Question), " "), agentQuestionMax),
			Details: cleanText(q.Details, agentFormDetails), Options: cleanOptions(q.Options)}
		if c.Question == "" {
			return nil, fmt.Errorf("question %d of the form is empty", i+1)
		}
		c.AllowText = len(c.Options) == 0 || q.AllowText == nil || *q.AllowText // as an ordinary question's
		out = append(out, c)
	}
	if len(out) == 0 {
		return nil, nil
	}
	return out, nil
}

// agentFormFallback fills in a form's ordinary-question fields for apps without forms: the first question's answers
// and a body that says what they answer. m.Details keeps the agent's own text for the apps that show the form.
func agentFormFallback(m *AgentMsg, pc string) {
	q := m.Questions[0]
	m.Details, m.Options, m.AllowText = m.Body, q.Options, q.AllowText
	var b strings.Builder
	if m.Details != "" {
		b.WriteString(m.Details + "\n\n")
	}
	fmt.Fprintf(&b, "**1. %s**", q.Question)
	if q.Details != "" {
		b.WriteString("\n" + q.Details)
	}
	if len(m.Questions) > 1 {
		b.WriteString("\n\nAlso in this form:")
		for i, o := range m.Questions[1:] {
			fmt.Fprintf(&b, "\n%d. %s", i+2, o.Question)
		}
		fmt.Fprintf(&b, "\n\nAn answer here answers question 1 only. To answer all %d together, open the form in Orbithread "+
			"on %s, or in an up-to-date Orbithread app.", len(m.Questions), cmpOrStr(pc, "the PC"))
	}
	m.Body = cleanText(b.String(), agentMaxText)
}

// agentFormAnswers checks a form's answers (one per question, each one of its buttons or, where allowed, typed)
// and fills in m.Answers and m.Answer, the summary older readers show. answers nil: the one answer of an app
// without forms (single), which answers the first question only.
func agentFormAnswers(m *AgentMsg, answers []string, single string) error {
	legacy := answers == nil
	if legacy {
		answers = make([]string, len(m.Questions))
		answers[0] = single
	} else if len(answers) != len(m.Questions) {
		return fmt.Errorf("answer each of the %d questions", len(m.Questions))
	}
	out := make([]string, len(answers))
	for i, a := range answers {
		a, q := cleanText(a, agentMaxText), m.Questions[i]
		switch {
		case a == "" && legacy && i > 0: // never shown there: not answered
		case a == "":
			return fmt.Errorf("question %d: answer it", i+1)
		case !q.AllowText && !slices.Contains(q.Options, a):
			return fmt.Errorf("question %d: choose one of its answers", i+1)
		}
		out[i] = a
	}
	m.Answers, m.Answer = out, cleanText(agentFormSummary(m.Questions, out), agentMaxText)
	return nil
}

// agentFormSummary is a form's answers as one text: "1. Deploy now?: Ship it", a line each.
func agentFormSummary(qs []AgentQuestion, answers []string) string {
	var b strings.Builder
	for i, q := range qs {
		a := "(not answered)"
		if i < len(answers) && answers[i] != "" {
			a = answers[i]
		}
		if i > 0 {
			b.WriteByte('\n')
		}
		fmt.Fprintf(&b, "%d. %s: %s", i+1, q.Question, a)
	}
	return b.String()
}
