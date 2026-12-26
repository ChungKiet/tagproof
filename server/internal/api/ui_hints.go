package api

// ruleHints says, in plain words, what a problem means for the business and where to look first.
// Shown under "How to fix" on the scan page, so it is written for a marketer as much as a developer.
var ruleHints = map[string]string{
	"step_failed":                "The test could not finish this journey (a button or field was not found), so later events were not checked. Update the selector in journeys.yaml, or check whether the page changed.",
	"missing_event":              "The plan expects this event at this step, but no tool received it. Check that the tag's trigger still matches the page (button text, dataLayer event name) and that the tag is published.",
	"duplicate_event":            "The same event reached the tool twice in one step, which can inflate reports. Look for two tags (or a tag and a hard-coded snippet) sending it, or a trigger that fires on every click.",
	"unexpected_event":           "An event fired where the plan says it must not (for example a purchase on a product page). Tighten the trigger so it only fires on the right page or action.",
	"duplicate_transaction":      "One order was sent more than once. Some tools recognise the repeat by its order or event id, others count it again. Fire the purchase tag once per order id (e.g. only on the first view of the thank-you page).",
	"missing_param":              "A required parameter is missing, so reports or ad optimisation lose that detail. Map it in the tag from the dataLayer variable named in the plan.",
	"wrong_type":                 "A parameter has the wrong type (text where a number is expected). Send numbers without currency symbols or quotes, e.g. value: 49.9.",
	"invalid_value":              "A parameter value does not match what the plan allows. Check the variable feeding it in the tag manager.",
	"missing_items":              "The ecommerce event has no items list, so product reports stay empty. Push the items array to the dataLayer with the event.",
	"item_field":                 "An item in the ecommerce list has a wrong field. Check the items array pushed to the dataLayer.",
	"item_missing_field":         "Items are missing a field the plan requires (often item_id or price). Add it to every item in the dataLayer push.",
	"value_mismatch":             "The value sent differs from the amount on the page. GA4 expects the goods without shipping and tax; ad tools usually get the order total. Decide which amount each tool should get, and compare it with that one.",
	"cross_tool_mismatch":        "The tools received different values for the same action, so their reports will not match. Feed all tags from the same dataLayer variable.",
	"inconsistent":               "The tools received different values for the same action, so their reports will not match. Feed all tags from the same dataLayer variable.",
	"missing_event_id":           "Without an event id, the ad platform cannot remove the duplicate when the server also sends this event. Send the same event id from the browser tag and the server.",
	"pii_leak":                   "Personal data (email, phone, name) was sent in clear text to a tool. This breaks the platforms' terms and privacy law. Remove it from URLs and parameters, or send it hashed where the platform supports it.",
	"consent_violation":          "A tag sent data before the visitor accepted cookies, or after they refused. Gate the tag on consent in the tag manager, or set Consent Mode defaults before any tag loads.",
	"consent_not_updated":        "The visitor answered the cookie banner, but the tools were not told. Call the consent update (gtag consent update / the CMP integration) when the banner is answered.",
	"unplanned_event":            "A tool received an event that is not in the tracking plan. Add it to the plan if it is wanted, or remove the tag.",
	"never_observed":             "This planned event did not appear in any journey. Either a journey does not cover it yet, or the tag never fires.",
	"requirement_not_checked":    "You require this event, but no visit got to the place where it should be sent, so nobody knows whether it works. See why the audit stops there, run a new audit once it gets further, and set the requirements again. A purchase is checked when you start a scan with a test order.",
	"gtm_tag_not_sent":           "The tag manager fired the tag, but no request left the browser. The tag's configuration (id, blocked script) is likely broken.",
	"hit_outside_gtm":            "This request does not come from the tag manager container (hard-coded in the page or a plugin). Move it into the container so it follows consent and versioning.",
	"server_event_missing":       "The plan says the server must also send this event (Conversions API / Events API), but nothing arrived. Check the backend integration on staging.",
	"server_dedup_missing_id":    "The server copy has no event id, so the platform can count the conversion twice. Send the browser's event id with the server event.",
	"server_dedup_id_mismatch":   "Browser and server sent different event ids for the same action, so deduplication fails and conversions double. Generate the id once and pass it to both.",
	"server_event_name_mismatch": "Browser and server use different event names, so the platform cannot pair them. Use exactly the same name on both sides.",
	"server_double_count":        "The same conversion was sent by the browser and the server. Send a shared event id (Meta, TikTok) or send it from one side only (GA4).",
	"server_identity_mismatch":   "The server sent a different user or browser id than the pixel, so the platform sees two people. Forward the browser's cookie ids (fbp, client_id) to the server.",
	"server_value_mismatch":      "Browser and server sent different values for the same order. Use the same amount on both sides.",
	"server_bad_timestamp":       "The server event time is wrong (in the future, too old, or in milliseconds instead of seconds). Send the time of the action in Unix seconds.",
	"server_unhashed_pii":        "The server sent personal data without hashing it. Normalise and SHA-256 hash email and phone before sending.",
	"server_missing_required":    "The server event lacks fields the API requires, so it may be rejected. Check the API's required fields (event time, action source, user data).",
	"server_consent_violation":   "The server sent a conversion for a visitor who refused cookies. Pass the consent choice to the backend and skip or flag those events.",
	"server_match_keys":          "The server event carries few customer details, so the platform matches fewer conversions. Add hashed email or phone, IP and user agent where consent allows.",
}

func ruleHint(rule string) string { return ruleHints[rule] }
