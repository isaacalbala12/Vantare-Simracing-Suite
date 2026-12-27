cbuffer Parametros : register(b0) {
    float intensidad;
    float centro;
};

struct Vertice {
    float4 posicion : SV_Position;
    float2 uv : TEXCOORD0;
};

Vertice vs(uint id : SV_VertexID) {
    Vertice v;
    v.uv = float2((id << 1) & 2, id & 2);
    v.posicion = float4(v.uv * float2(2, -2) + float2(-1, 1), 0, 1);
    return v;
}

float4 ps(Vertice v) : SV_Target {
    float horizontal = 1 - smoothstep(0, 0.65, abs(v.uv.x - centro));
    float vertical = 1 - smoothstep(0, 0.5, abs(v.uv.y - 0.5));
    float alfa = 0.28 * saturate(intensidad) * horizontal * vertical;
    return float4(float3(1, 0.45, 0.30) * alfa, alfa);
}
