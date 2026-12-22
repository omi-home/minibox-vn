// Package identity chứa client Go sinh từ contracts/openapi/identity.yaml.
package identity

//go:generate go tool oapi-codegen -config oapi-codegen.yaml -o identity.gen.go ../../../../../../../contracts/openapi/identity.yaml
