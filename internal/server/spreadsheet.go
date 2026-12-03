package server

// Cells of a CSV export, written so a spreadsheet shows them as text.

import (
	"strings"
	"unicode/utf8"
)

// formulaStarts are the characters a spreadsheet takes a cell starting with
// as a formula, which runs when the file is opened and can reach out of it:
// = + - @, a tab, a return or a line feed before one, and the full-width = + - @ that
// some spreadsheets read as the plain ones.
const formulaStarts = "=+-@\t\r\n＝＋－＠"

// spreadsheetText makes a text cell, or a column's name, one a spreadsheet
// shows as text: one that starts like a formula gets a ' in front. Every
// CSV export writes its text through it. A number is not text and is
// written as it is, so -5 stays a number.
func spreadsheetText(cell string) string {
	if first, _ := utf8.DecodeRuneInString(cell); cell != "" && strings.ContainsRune(formulaStarts, first) {
		return "'" + cell
	}
	return cell
}
