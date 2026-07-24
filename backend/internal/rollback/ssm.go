package rollback

import (
	"context"
	"errors"
	"fmt"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ssm"
	"github.com/aws/aws-sdk-go-v2/service/ssm/types"
)

type SSMAPI interface {
	GetParameter(context.Context, *ssm.GetParameterInput, ...func(*ssm.Options)) (*ssm.GetParameterOutput, error)
}

type SSMReader struct{ client SSMAPI }

func NewSSMReader(client SSMAPI) *SSMReader { return &SSMReader{client: client} }

func (r *SSMReader) Get(ctx context.Context, name string) (string, error) {
	if name == "" {
		return "", nil
	}
	result, err := r.client.GetParameter(ctx, &ssm.GetParameterInput{Name: aws.String(name), WithDecryption: aws.Bool(true)})
	if err != nil {
		var notFound *types.ParameterNotFound
		if errors.As(err, &notFound) {
			return "", nil
		}
		return "", fmt.Errorf("get SSM parameter %s: %w", name, err)
	}
	return aws.ToString(result.Parameter.Value), nil
}
