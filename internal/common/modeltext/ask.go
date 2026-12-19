package modeltext

import "fmt"

// ask_user 工具的模型面结果文案（D184）：拒绝回答、用户不在场、单题未答与答案回填。
const (
	// AskDismissed 用户点了「忽略」= 放弃全部（D184 规则三）。
	AskDismissed = "The user dismissed the questions without answering. Proceed with your best judgement and state your assumptions."
	// AskAway 无人值守：用户不在，没人能答（D184 规则九）。
	AskAway = "The user is not available to answer (unattended run). Proceed with your best judgement, state your assumptions, and do not ask again."
	// AskUnanswered 单题未答（多题时用户可能只答了一部分）。
	AskUnanswered = "Unanswered"
	askAnswerFmt  = "User has answered your questions: %s."
)

// AskAnswer 把答案对（`"Q1"="A1"; "Q2"="Unanswered"`）拼成模型可读的一行。
func AskAnswer(pairs string) string { return fmt.Sprintf(askAnswerFmt, pairs) }
