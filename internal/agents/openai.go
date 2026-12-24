package agents

import (
	"context"
	"errors"
)

func executeOpenAI(ctx context.Context, cfg Config, req Request) (Result, error) {
	if cfg.Model == "" {
		return Result{}, errors.New("provider model required")
	}
	payload := map[string]any{"model": cfg.Model, "stream": false, "messages": []map[string]string{{"role": "system", "content": req.Instructions}, {"role": "user", "content": req.Input}}}
	var response struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
			FinishReason string `json:"finish_reason"`
		} `json:"choices"`
	}
	if err := post(ctx, cfg, payload, &response); err != nil {
		return Result{}, err
	}
	if len(response.Choices) == 0 || response.Choices[0].FinishReason != "stop" {
		return Result{}, errors.New("provider did not return a completed text result")
	}
	return Result{Output: response.Choices[0].Message.Content, CostMicros: -1}, nil
}
