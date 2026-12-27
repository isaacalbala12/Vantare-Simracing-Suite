struct Vertice {
    float4 posicion : SV_Position;
    float4 color : COLOR;
};

Vertice vs(float2 posicion : POSITION, float4 color : COLOR) {
    Vertice v;
    v.posicion = float4(posicion, 0, 1);
    v.color = color;
    return v;
}

float4 ps(Vertice v) : SV_Target {
    return v.color;
}
