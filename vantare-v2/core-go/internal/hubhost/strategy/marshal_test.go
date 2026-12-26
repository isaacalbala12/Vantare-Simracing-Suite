package strategy

import "vantare/core/internal/jsonx"

func marshal(v any) ([]byte, error) { return jsonx.Marshal(v) }
