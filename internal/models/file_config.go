package models

// FileConfig represents file generation configuration
type FileConfig struct {
	OutputPath string `json:"output_path"`
}

// SetOutputPathRequest represents request to set new output path
type SetOutputPathRequest struct {
	Path string `json:"path" binding:"required"`
}
