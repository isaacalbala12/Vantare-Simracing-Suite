package flows

func (c *Consumer) Cursor() Cursor { return c.cursor }

// Ack reconoce solo la entrega pendiente; sin entrega no avanza.
func (c *Consumer) Ack() {
	if c.pending.Tag != DeliveryNone {
		c.cursor, c.pending = c.pending.Cursor(), Delivery{}
	}
}
