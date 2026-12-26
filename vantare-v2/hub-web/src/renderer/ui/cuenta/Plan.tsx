import { useState } from "react";
import type {
  AccountRequest,
  AccountView,
  CloudPlanKind,
  Product,
} from "../../../contract/generated/account";
import { accountOptions } from "../../../contract/generated/account";
import {
  accountText,
  licenseTime,
  cuentaText as text,
} from "../../i18n/account.es";
import { Button } from "../Button";
import { Apartado, Fila } from "../kit/Apartado";

/** El plan que se puede afirmar: el del servidor y, sin él, lo que firma la licencia. */
export function planKind(value: AccountView): CloudPlanKind | undefined {
  const cloud = value.cloud.account?.plan.kind;
  if (value.license?.tester) return "tester";
  if (cloud) return cloud;
  return value.plan.kind === "founders" ? "founders" : undefined;
}

export function Plan({
  value,
  disabled,
  run,
}: {
  value: AccountView;
  disabled: boolean;
  run: (request: AccountRequest) => void;
}) {
  const [offer, setOffer] = useState<Product>();
  const license = value.license;
  const verified = value.verified && !value.blocked;
  const kind = planKind(value);
  const cloud = value.cloud.account?.plan;
  const check = (label: string) => (
    <Button
      variant="primary"
      disabled={disabled}
      onClick={() => run({ method: "account.check" })}
    >
      {label}
    </Button>
  );
  const billing = (label: string) =>
    value.portal && (
      <Button
        disabled={disabled}
        onClick={() => run({ method: "account.portal", page: "billing" })}
      >
        {label}
      </Button>
    );
  const buy = (product: Product) =>
    run({ method: "account.purchase", product });
  const waiting = value.purchase.waiting;
  // Un tester nunca ve una compra; quien ya tiene Founders, tampoco.
  const canBuy =
    !waiting && kind !== "tester" && kind !== "founders" && !license?.tester;

  let row = (
    <Fila title={verified ? text.verified : text.unverified} bad={!verified}>
      {check(text.check)}
    </Fila>
  );
  if (license?.untilMs != null && license.status !== "active")
    row = (
      <Fila
        bad
        title={
          license.status === "grace"
            ? accountText.grace(licenseTime(license.untilMs))
            : text.expiring(license.untilMs)
        }
        detail={license.status === "expiring" ? text.expiringHelp : undefined}
      >
        {check(text.renewNow)}
      </Fila>
    );
  else if (value.plan.kind === "denied")
    // El motivo del bloqueo manda sobre el plan que cuente el servidor.
    row = (
      <Fila bad title={value.plan.text}>
        {check(text.check)}
        {(kind === "pro" || kind === "proPlus") && billing(text.card)}
      </Fila>
    );
  else if (kind === "tester" && verified)
    row = (
      <Fila
        title={text.testerPlan}
        detail={
          license?.untilMs != null
            ? text.renewsUntil(license.untilMs)
            : text.noPurchase
        }
      />
    );
  else if (kind === "founders")
    row = (
      <Fila title={text.foundersPlan} detail={text.foundersPaid}>
        {billing(text.receipt)}
      </Fila>
    );
  else if (kind === "pro" || kind === "proPlus")
    row = (
      <Fila
        title={text.price(
          text.planNames[kind],
          cloud?.amountCents ?? null,
          cloud?.currency ?? null,
          cloud?.interval ?? null,
        )}
        detail={
          cloud?.paidUntilMs != null
            ? text.paidUntil(cloud.paidUntilMs, cloud.renews)
            : undefined
        }
      >
        {!verified && check(text.check)}
        {billing(text.card)}
      </Fila>
    );
  else if (kind === "free")
    row = <Fila title={text.freePlan} detail={text.freeHelp} />;

  const tariffs = canBuy && (kind === "free" || (!kind && !verified));
  return (
    <Apartado title={text.planTitle}>
      {waiting ? (
        <Fila title={text.waiting} detail={value.purchase.message}>
          <Button
            disabled={disabled}
            onClick={() => run({ method: "account.purchaseStop" })}
          >
            {text.stopWaiting}
          </Button>
        </Fila>
      ) : (
        row
      )}
      {canBuy && (kind === "pro" || kind === "proPlus") && (
        <Fila title={text.upgrade} detail={text.upgradeHelp}>
          <Button disabled={disabled} onClick={() => buy("founders")}>
            {text.upgradeAction}
          </Button>
        </Fila>
      )}
      {tariffs && (
        <div className="v-cuenta-offers">
          <fieldset>
            <legend className="v-sr-only">{text.offers}</legend>
            {accountOptions.products.map((product) => {
              const tariff = text.tariffs[product];
              return (
                <label key={product}>
                  <input
                    type="radio"
                    name="tariff"
                    checked={offer === product}
                    onChange={() => setOffer(product)}
                  />
                  <b>{tariff.name}</b>
                  <strong>{tariff.price}</strong>
                  <span>{tariff.per}</span>
                  <span>{tariff.gets}</span>
                </label>
              );
            })}
          </fieldset>
          {offer && (
            <div className="v-cuenta-buy">
              <Button
                variant="primary"
                disabled={disabled}
                onClick={() => buy(offer)}
              >
                {text.tariffs[offer].buy}
              </Button>
              <p>
                {offer === "founders" ? "" : text.renewsNote}
                {text.polarNote}
              </p>
            </div>
          )}
        </div>
      )}
    </Apartado>
  );
}
