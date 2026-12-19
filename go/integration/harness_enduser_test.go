//go:build integration

package integration

// EndUserKeys are the span attributes that name the end user: ctxflow.end_user.id and every dialect source that maps
// to it as a plain copy. The test owns this list: the SQL function ctxflow_trace_names_user must read exactly these keys.
var EndUserKeys = []string{
	"ctxflow.end_user.id",
	"enduser.id",
	"langfuse.user.id",
	"traceloop.association.properties.user_id",
	"user.id",
}
