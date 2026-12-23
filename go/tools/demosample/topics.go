package main

import "fmt"

// orderInfo is an order the MCP tool get_order_status answers about.
type orderInfo struct {
	id     string
	status string
}

// answerContext is what an answer can quote besides the documents.
type answerContext struct {
	// served returns the revision label the index served for a document.
	served func(docID string) string
	order  *orderInfo
	// ticket is the id of the ticket created; it is empty when the tool failed.
	ticket string
}

// chunkRef is a chunk of a document that a search returns: document id and position.
type chunkRef struct {
	docID    string
	position int
}

// selectionStep is a step between the search and the model: it receives the chunks of the step before it and passes on
// the first keep of them.
type selectionStep struct {
	name   string
	reason string
	keep   int
	// silent means the step does not say what it received.
	silent bool
}

var (
	reranker      = selectionStep{name: "bge-reranker", keep: 2}
	decisionModel = selectionStep{name: "decision_model", reason: "not useful for the question", keep: 1}
)

// searchSpec is the search the agent runs: its query, the chunks it gets, best first, and the steps after it.
type searchSpec struct {
	query string
	items []chunkRef
	steps []selectionStep
}

// topicSpec is one kind of question.
type topicSpec struct {
	questions []string
	search    *searchSpec
	// tool is "order", "ticket" or empty.
	tool string
	// model is the model the turn runs on.
	model  string
	answer func(ctx answerContext) string
}

const (
	vacation        = "policies/vacation"
	supportIncident = "it/support-incidents"
	infoSecurity    = "policies/information-security"
	remoteWork      = "policies/remote-work"
	travelExpenses  = "policies/travel-and-expenses"
	training        = "hr/training"
	procurement     = "operations/procurement"
	dataProtection  = "compliance/data-protection"
	customerService = "operations/customer-service"
	devices         = "it/devices"

	onboarding        = "hr/onboarding"
	performanceReview = "hr/performance-review"
)

const (
	smallModel = "gpt-4o-mini"
	largeModel = "gpt-4o"
)

// orders are the orders the MCP tool knows, with what it answers.
var orders = []orderInfo{
	{"ORD-48210", "delivered to the Zaragoza warehouse"},
	{"ORD-48211", "in transit, delivery expected tomorrow"},
	{"ORD-48212", "awaiting pickup at the Valencia hub"},
	{"ORD-48213", "delayed at the Madrid hub because of a routing issue"},
	{"ORD-48214", "out for delivery, arriving today before 18:00"},
	{"ORD-48215", "delivered and signed for by the recipient"},
	{"ORD-48216", "in transit, with a stop in Seville"},
	{"ORD-48217", "packed at the warehouse, leaving on the next truck"},
}

// orderPool holds the ids of the orders the nightly job writes (a superset of the ones the tool reads).
var orderPool = buildOrderPool(30)

func buildOrderPool(size int) []string {
	pool := make([]string, size)
	for i := range pool {
		pool[i] = fmt.Sprintf("ORD-%d", 48210+i)
	}
	return pool
}

// fixedAnswer is an answer that does not depend on the context.
func fixedAnswer(answer string) func(answerContext) string {
	return func(answerContext) string { return answer }
}

// byRevision answers with first when the index served the first revision of the document, and with later otherwise.
func byRevision(docID, first, later string) func(answerContext) string {
	return func(ctx answerContext) string {
		if ctx.served(docID) == "v1" {
			return first
		}
		return later
	}
}

func orderAnswer(ctx answerContext) string {
	if ctx.order == nil {
		return "I could not look up the order right now."
	}
	return fmt.Sprintf("Order %s is %s.", ctx.order.id, ctx.order.status)
}

func ticketAnswer(ctx answerContext) string {
	if ctx.ticket == "" {
		return "I could not create the ticket right now because the incident system is not responding. " +
			"Try again in a few minutes or write to support@altamira.example."
	}
	return fmt.Sprintf("I opened ticket %s with the appropriate priority. You will receive a confirmation email.", ctx.ticket)
}

// topics are the kinds of question, by key.
var topics = map[string]topicSpec{
	"vac_days": {
		questions: []string{
			"How many vacation days do I get per year?",
			"How much vacation am I entitled to this year?",
		},
		search: &searchSpec{"vacation days per year", []chunkRef{{vacation, 0}, {vacation, 2}, {vacation, 1}}, []selectionStep{reranker, decisionModel}},
		model:  smallModel,
		answer: byRevision(vacation,
			"You get 22 paid working days of vacation per calendar year, with no extra days for length of service.",
			"You get 25 working days of vacation per year, and 2 more from your fifth year of service."),
	},
	"vac_request": {
		questions: []string{
			"How far in advance do I have to request vacation?",
			"How do I request vacation?",
		},
		search: &searchSpec{"vacation request notice", []chunkRef{{vacation, 1}, {vacation, 2}, {vacation, 0}}, nil},
		model:  smallModel,
		answer: fixedAnswer("You request it in the people portal at least 15 calendar days in advance. " +
			"Your manager has five working days to approve it."),
	},
	"remote_work": {
		questions: []string{
			"How many days a week can I work remotely?",
			"Can I work remotely if I work in the warehouse?",
		},
		search: &searchSpec{"remote work days per week", []chunkRef{{remoteWork, 1}, {remoteWork, 0}, {remoteWork, 2}}, nil},
		model:  smallModel,
		answer: fixedAnswer("You can work remotely up to two days a week, if your role does not require constant physical presence. " +
			"Warehouse and delivery roles are excluded."),
	},
	"expenses": {
		questions: []string{
			"How much can I spend without a receipt on a trip?",
			"How do I submit expenses for a trip?",
		},
		search: &searchSpec{"travel expenses without receipt", []chunkRef{{travelExpenses, 0}, {travelExpenses, 2}, {travelExpenses, 1}}, nil},
		model:  smallModel,
		answer: fixedAnswer("Expenses without a receipt are accepted up to 50 euros per day. " +
			"The rest is reimbursed against receipts, which you submit in the portal within ten days of the trip."),
	},
	"training": {
		questions: []string{
			"What training budget do I have?",
			"How do I request a course?",
		},
		search: &searchSpec{"annual training budget", []chunkRef{{training, 0}, {training, 1}, {training, 2}}, nil},
		model:  smallModel,
		answer: fixedAnswer("Each person has 800 euros a year for external training. " +
			"The request is made in the people portal and requires approval from your manager and validation from People."),
	},
	"support": {
		questions: []string{
			"My laptop will not boot, how soon will someone help me?",
			"What is the response time for a critical incident?",
		},
		search: &searchSpec{"critical incident response time", []chunkRef{{supportIncident, 1}, {supportIncident, 2}, {supportIncident, 0}}, []selectionStep{reranker, decisionModel}},
		model:  smallModel,
		answer: byRevision(supportIncident,
			"Critical incidents get a first response within 4 hours, and high-priority ones within 1 working day.",
			"Critical incidents get a first response within 2 hours, and high-priority ones within 8 working hours."),
	},
	"password": {
		questions: []string{
			"What is the minimum length of my password?",
			"How often do I have to change my password?",
		},
		search: &searchSpec{"minimum password length", []chunkRef{{infoSecurity, 0}, {infoSecurity, 1}, {dataProtection, 2}}, []selectionStep{reranker}},
		model:  smallModel,
		answer: byRevision(infoSecurity,
			"The password must be at least 10 characters long and renewed every 90 days. "+
				"Two-factor authentication is mandatory for remote access and administrators.",
			"The password must be at least 14 characters long and is no longer renewed periodically."),
	},
	"procurement": {
		questions: []string{
			"When do I need a second signatory for a purchase?",
			"How many quotes do I need to request to buy something for 2,000 euros?",
		},
		search: &searchSpec{"purchase approval and signatories", []chunkRef{{procurement, 1}, {procurement, 2}, {procurement, 0}}, []selectionStep{{name: "fit_prompt", reason: "token budget", keep: 2}}},
		model:  smallModel,
		answer: fixedAnswer("Purchases above 3,000 euros also require a second signatory from general management. " +
			"Above 1,500 euros you must request at least three comparable quotes."),
	},
	"breaches": {
		questions: []string{
			"We lost a laptop with customer data, what do I do?",
			"How soon do we have to report a data breach?",
		},
		search: &searchSpec{"personal data breach notification", []chunkRef{{dataProtection, 2}, {dataProtection, 1}, {devices, 2}}, nil},
		model:  largeModel,
		answer: fixedAnswer("Notify support and the data protection officer immediately. " +
			"If personal data is affected, the supervisory authority must be notified within 72 hours of becoming aware of it."),
	},
	"customer_service": {
		questions: []string{
			"How quickly do we have to answer a customer?",
			"What do I do if a shipment has not been updated for days?",
		},
		search: &searchSpec{"customer service deadlines", []chunkRef{{customerService, 1}, {customerService, 2}, {customerService, 0}}, []selectionStep{{name: "bge-reranker", keep: 2, silent: true}}},
		model:  smallModel,
		answer: fixedAnswer("Every inquiry gets a first response within 24 hours at most. " +
			"If a shipment has gone more than 24 hours without an update, an incident is opened with the origin hub and the customer is notified."),
	},
	"order": {
		questions: []string{
			"Can you tell me how the order is going?",
			"What is the status of my customer's order?",
			"The customer is asking about their shipment, can you locate it?",
		},
		tool:   "order",
		model:  largeModel,
		answer: orderAnswer,
	},
	"ticket": {
		questions: []string{
			"Please open an incident.",
			"Create a ticket with what I have told you.",
		},
		tool:   "ticket",
		model:  largeModel,
		answer: ticketAnswer,
	},
	"hello": {
		questions: []string{"Hello, what can you do for me?"},
		model:     smallModel,
		answer: fixedAnswer("Hello, I am Trix, the Altamira Logistics assistant. " +
			"I can look up internal policies, check the status of an order and open support incidents."),
	},
}
