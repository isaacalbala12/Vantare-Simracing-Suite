import type { EffectEvent } from "../_shared/effects.ts";
import { getSupabaseAdmin } from "../_shared/supabase-admin.ts";
export * from "../_shared/effects.ts";

export async function recordEffect(
  actor: string,
  event: EffectEvent,
  account: string,
): Promise<boolean> {
  const { data, error } = await getSupabaseAdmin().rpc(
    "native_admin_record_effect",
    {
      p_actor: actor,
      p_event: event,
      p_account: account,
    },
  );
  if (error) throw error;
  return data === true;
}
