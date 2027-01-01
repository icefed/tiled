package tiled

import (
	"context"
	"net/http"
	"reflect"
	"testing"
)

func Test_buildRequest(t *testing.T) {
	type args struct {
		url     string
		method  string
		options *RequestOptions
	}
	tests := []struct {
		name    string
		args    args
		want    *http.Request
		wantErr bool
	}{
		// TODO: Add test cases.
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := buildRequest(context.Background(), tt.args.url, tt.args.method, tt.args.options)
			if (err != nil) != tt.wantErr {
				t.Errorf("buildRequest() error = %v, wantErr %v", err, tt.wantErr)
				return
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("buildRequest() = %v, want %v", got, tt.want)
			}
		})
	}
}
