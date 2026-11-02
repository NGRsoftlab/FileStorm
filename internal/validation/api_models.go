package validation

type ErrorResponse struct {
	Error string `json:"error"`
}

type SessionRequest struct {
	Token string `json:"token" example:"<VALIDATION_ADMIN_TOKEN>"`
}

type SessionResponse struct {
	Authenticated bool `json:"authenticated"`
}

type MessageResponse struct {
	Message string `json:"message"`
}

type RetryRequest struct {
	ID string `json:"id"`
}

type FingerprintRequest struct {
	Host string `json:"host" example:"10.130.7.35"`
	Port int    `json:"port" example:"22"`
}

type FingerprintResponse struct {
	Fingerprint string `json:"fingerprint"`
}

type ConnectionResponse struct {
	OK      bool          `json:"ok"`
	Folders []FolderCheck `json:"folders"`
}
