package exsignatures

import "github.com/XiaoConstantine/dspy-go/pkg/core"

var PreprocessQuestionsSignature core.Signature = core.NewSignature(
	[]core.InputField{
		{Field: core.NewField("input_prompt", core.WithDescription(
			"General prompt for this task. May contain more specialised information to pay attention to.",
		))},
		{Field: core.NewField("input_context", core.WithDescription(
			"Domain-related information, contains student's notes, previous exam questions, slides and other information.",
		))},
	},
	[]core.OutputField{
		{Field: core.NewField("output_context", core.WithCustomPrefix("OutputContext:"), core.WithDescription(
			"All domain-related relevant context, structured, and preprocessed to be used to provide context to generate new possible exam questions.",
		))},
		{Field: core.NewField("output_content", core.WithCustomPrefix("OutputContent:"), core.WithDescription(
			"A JSON array of strings containing previous exam or training questions found in the input context, to be used as a style hint for how possible new questions may be formulated.",
		))},
	},
).WithInstruction(`Preprocess the provided context into structured domain context and extract previous exam or training questions.
Return exactly these sections:
OutputContext:
<structured context>
OutputContent:
<JSON array of strings>`)

var GenerateQuestionsSignature core.Signature = core.NewSignature(
	[]core.InputField{
		{Field: core.NewField("input_content", core.WithDescription(
			"JSON array of strings containing prior exam questions found in notes, giving guidance on how to formulate new questions.",
		))},
		{Field: core.NewField("input_context", core.WithDescription(
			"All relevant domain-related context found in student's notes. New questions can incorporate or ask any of this given context.",
		))},
		{Field: core.NewField("input_prompt", core.WithDescription(
			"General prompt for this task. May contain more specialised info to pay attention to.",
		))},
		{Field: core.NewField("num_questions", core.WithDescription(
			"Number of new questions to generate. Follow this precisely.",
		))},
		{Field: core.NewField("language", core.WithDescription(
			"Language to use for generated questions. Please only stick to that language, exceptions can be specific keywords. If for example the language is Korean, only use hangeul characters and no latin characters.",
		))},
		{Field: core.NewField("question_types", core.WithDescription(
			"JSON array of strings containing question types to generate. Guidelines are: - Multiple Choice: A question with several answer options, only one of which is correct. You MUST provide the answer options in your generated response. - True/False: A statement that the student must identify as true or false. - Short Answer: A question that requires a brief, written response. If all three types are selected, you MUST provide questions for each type.",
		))},
	},
	[]core.OutputField{
		{Field: core.NewField("output_content", core.WithCustomPrefix("OutputContent:"), core.WithDescription(
			"JSON array of objects containing newly generated exam questions. Each object must have a type field matching one of the requested question types and a question field containing the full question. Every Multiple Choice question and its answer options must be in the same question field, with each option on a separate line.",
		))},
		{Field: core.NewField("topic", core.WithCustomPrefix("Topic:"), core.WithDescription(
			"Short Title for the generated set of questions.",
		))},
	},
).WithInstruction(`Generate new possible exam questions based on the prior questions, domain context, and task prompt.
You must produce both output fields. Start your response exactly like this:
OutputContent:
<JSON array of objects with exactly num_questions questions; each object has "type" and "question" fields>
Topic:
<short title>
Do not omit OutputContent.
Each type must exactly match one of the requested question_types. Every Multiple Choice question must include all answer options directly in its question field, with each option on a separate line.`)

var GenerateAnswersSignature core.Signature = core.NewSignature(
	[]core.InputField{
		{Field: core.NewField("input_content", core.WithDescription(
			"JSON array of strings containing previously generated questions about the given context.",
		))},
		{Field: core.NewField("input_context", core.WithDescription(
			"All relevant domain-related context found in student's notes. Use this information to generate correct answers for the given questions.",
		))},
		{Field: core.NewField("input_question_types", core.WithDescription(
			"JSON array of strings containing question types. The given input questions and this question_types list are in correct order, so you can match them directly.",
		))},
		{Field: core.NewField("input_prompt", core.WithDescription(
			"Generic prompt for your current task. Please follow given instructions closely.",
		))},
	},
	[]core.OutputField{
		{Field: core.NewField("output_content", core.WithCustomPrefix("OutputContent:"), core.WithDescription(
			"JSON array of answer strings in the same order as the input questions. Include exactly one non-empty answer for each question.",
		))},
	},
).WithInstruction(`Generate correct answers for the provided questions using the given domain context.
You must provide one non-empty answer for every input question.
For Multiple Choice questions, include the correct option label and answer text if available, for example "(B) Prompt repetition".
Return exactly this section:
OutputContent:
<JSON array of answer strings in the same order as the input questions>`)
