package wire

// RPCStatus is the error body of the routes under /v1: the google.rpc.Status of OTLP, as JSON.
type RPCStatus struct {
	Code    uint32 `json:"code"`
	Message string `json:"message"`
}

// The google.rpc.Code values those bodies use.
const (
	RPCInvalidArgument   uint32 = 3
	RPCNotFound          uint32 = 5
	RPCResourceExhausted uint32 = 8
	RPCUnavailable       uint32 = 14
	RPCUnauthenticated   uint32 = 16
)
