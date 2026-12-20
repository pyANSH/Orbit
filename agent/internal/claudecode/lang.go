// SPDX-License-Identifier: GPL-3.0-or-later

package claudecode

import "strings"

// PromptLanguages is added to Prompt when the user speaks other languages (their English names) to Orbit.
func PromptLanguages(names []string) string {
	return "The user speaks " + strings.Join(names, ", ") + ". The speech model may misspell words. " +
		"Answer in the language the question was asked in.\n"
}

// PromptHindiEnglish is added to Prompt when the user speaks Hindi and English to Orbit (PROTOCOL 49.15).
const PromptHindiEnglish = `The user speaks Hindi and English, often both in one sentence. ` +
	`The speech model may write Hindi in Devanagari or in Latin letters, write English words in Devanagari, ` +
	`and misspell words in either language. ` +
	`Answer in the language the question was asked in: English for English, Hindi for Hindi, ` +
	`and the same mix of Hindi and English for a mixed question. ` +
	`Write Hindi in Devanagari and English words in Latin letters.` + "\n"
