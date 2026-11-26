package models

import "testing"

func TestLayoutDesignChargeRequestValidate(t *testing.T) {
	tests := []struct {
		name      string
		operation string
		credits   int
		wantErr   bool
	}{
		{name: "plan", operation: "plan", credits: 1},
		{name: "edit clarification", operation: "edit", credits: 1},
		{name: "full edit", operation: "edit", credits: 2},
		{name: "unknown operation", operation: "render", credits: 1, wantErr: true},
		{name: "too many credits", operation: "scene", credits: 2, wantErr: true},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			req := &LayoutDesignChargeRequest{Operation: test.operation, Credits: test.credits}
			err := req.Validate()
			if (err != nil) != test.wantErr {
				t.Fatalf("Validate() error = %v, wantErr %v", err, test.wantErr)
			}
		})
	}
}
