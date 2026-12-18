package geminiweb

import (
	"encoding/json"
	"errors"
	"net/http"
	"time"
)

func decodeResponses(raw []byte) (chatRequest, error) {
	var r struct {
		Model             string            `json:"model"`
		Instructions      string            `json:"instructions"`
		Input             json.RawMessage   `json:"input"`
		Tools             []json.RawMessage `json:"tools"`
		ToolChoice        json.RawMessage   `json:"tool_choice"`
		ParallelToolCalls *bool             `json:"parallel_tool_calls"`
		Stream            bool              `json:"stream"`
		PreviousResponse  string            `json:"previous_response_id"`
	}
	if err := json.Unmarshal(raw, &r); err != nil {
		return chatRequest{}, err
	}
	if r.PreviousResponse != "" {
		return chatRequest{}, errors.New("previous_response_id is unsupported; send the complete input history")
	}
	out := chatRequest{Model: r.Model, Stream: r.Stream, ToolChoice: r.ToolChoice, ParallelToolCalls: r.ParallelToolCalls}
	if r.Instructions != "" {
		out.Messages = append(out.Messages, message{Role: "system", Content: jsonText(r.Instructions)})
	}
	var input string
	if json.Unmarshal(r.Input, &input) == nil {
		out.Messages = append(out.Messages, message{Role: "user", Content: jsonText(input)})
	} else {
		var items []struct {
			Type      string          `json:"type"`
			Role      string          `json:"role"`
			Content   json.RawMessage `json:"content"`
			CallID    string          `json:"call_id"`
			Name      string          `json:"name"`
			Arguments string          `json:"arguments"`
			Output    json.RawMessage `json:"output"`
		}
		if err := json.Unmarshal(r.Input, &items); err != nil {
			return out, err
		}
		for _, item := range items {
			switch item.Type {
			case "", "message":
				out.Messages = append(out.Messages, message{Role: item.Role, Content: item.Content})
			case "function_call":
				out.Messages = append(out.Messages, message{Role: "assistant", ToolCalls: []toolCall{{
					ID: item.CallID, Type: "function", Function: function{Name: item.Name, Arguments: item.Arguments},
				}}})
			case "function_call_output":
				output := item.Output
				if len(output) == 0 {
					output = jsonText("")
				}
				out.Messages = append(out.Messages, message{Role: "tool", ToolCallID: item.CallID, Content: output})
			case "reasoning":
				// Replay contains no user-visible reasoning text needed by the website.
			default:
				return out, errors.New("unsupported Responses input item: " + item.Type)
			}
		}
	}
	for _, rawTool := range r.Tools {
		var t struct {
			Type        string          `json:"type"`
			Name        string          `json:"name"`
			Description string          `json:"description"`
			Parameters  json.RawMessage `json:"parameters"`
		}
		if err := json.Unmarshal(rawTool, &t); err != nil || t.Type != "function" || t.Name == "" {
			return out, errors.New("only Responses function tools are supported")
		}
		out.Tools = append(out.Tools, tool{Type: "function", Function: function{
			Name: t.Name, Description: t.Description, Parameters: t.Parameters,
		}})
	}
	if len(r.ToolChoice) > 0 && trimJSON(r.ToolChoice)[0] == '{' {
		var choice struct{ Type, Name string }
		if json.Unmarshal(r.ToolChoice, &choice) != nil || choice.Type != "function" {
			return out, errors.New("unsupported Responses tool_choice")
		}
		out.ToolChoice, _ = json.Marshal(map[string]any{"type": "function", "function": map[string]string{"name": choice.Name}})
	}
	return out, nil
}

func writeResponses(w http.ResponseWriter, req chatRequest, a answer) {
	id := "resp_" + randomID()
	output := []map[string]any{}
	if a.Content != "" {
		output = append(output, map[string]any{
			"id": "msg_" + randomID(), "type": "message", "role": "assistant", "status": "completed",
			"content": []any{map[string]any{"type": "output_text", "text": a.Content, "annotations": []any{}}},
		})
	}
	for _, c := range a.ToolCalls {
		output = append(output, map[string]any{
			"id": "fc_" + randomID(), "type": "function_call", "status": "completed",
			"call_id": c.ID, "name": c.Function.Name, "arguments": c.Function.Arguments,
		})
	}
	response := map[string]any{
		"id": id, "object": "response", "created_at": time.Now().Unix(),
		"status": "completed", "model": req.Model, "output": output,
	}
	if !req.Stream {
		writeJSON(w, http.StatusOK, response)
		return
	}
	sequence := 0
	emit := func(event string, fields map[string]any) {
		fields["type"], fields["sequence_number"] = event, sequence
		sequence++
		sse(w, event, fields)
	}
	emit("response.created", map[string]any{"response": map[string]any{
		"id": id, "object": "response", "status": "in_progress", "output": []any{},
	}})
	for i, item := range output {
		header := map[string]any{"id": item["id"], "type": item["type"], "status": "in_progress"}
		if item["type"] == "function_call" {
			header["call_id"], header["name"], header["arguments"] = item["call_id"], item["name"], ""
		} else {
			header["role"], header["content"] = "assistant", []any{}
		}
		emit("response.output_item.added", map[string]any{"output_index": i, "item": header})
		if item["type"] == "function_call" {
			emit("response.function_call_arguments.delta", map[string]any{
				"output_index": i, "item_id": item["id"], "delta": item["arguments"],
			})
			emit("response.function_call_arguments.done", map[string]any{
				"output_index": i, "item_id": item["id"], "arguments": item["arguments"],
			})
		} else {
			emit("response.content_part.added", map[string]any{
				"output_index": i, "item_id": item["id"], "content_index": 0,
				"part": map[string]any{"type": "output_text", "text": "", "annotations": []any{}},
			})
			emit("response.output_text.delta", map[string]any{
				"output_index": i, "item_id": item["id"], "content_index": 0, "delta": a.Content,
			})
			emit("response.output_text.done", map[string]any{
				"output_index": i, "item_id": item["id"], "content_index": 0, "text": a.Content,
			})
			emit("response.content_part.done", map[string]any{
				"output_index": i, "item_id": item["id"], "content_index": 0,
				"part": map[string]any{"type": "output_text", "text": a.Content, "annotations": []any{}},
			})
		}
		emit("response.output_item.done", map[string]any{"output_index": i, "item": item})
	}
	emit("response.completed", map[string]any{"response": response})
}
