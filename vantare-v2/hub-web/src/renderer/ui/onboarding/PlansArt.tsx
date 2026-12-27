import pro from "../../assets/onboarding/pro.png?url";
import { cuentaText } from "../../i18n/account.es";
import { onboardingChoicesText } from "../../i18n/onboarding";
import { onboardingStepsText as text } from "../../i18n/onboarding-pasos";
import { Button } from "../Button";
import "./plans-art.css";

/** Gratis y Pro, con los mismos textos y precios que Cuenta. */
export function PlansArt({
  onPrices,
  onPro,
  proDescription,
  proPending = false,
  pending = false,
}: {
  onPrices: () => void;
  onPro?: () => void;
  proDescription?: string;
  proPending?: boolean;
  pending?: boolean;
}) {
  const { proMonthly, proAnnual } = cuentaText.tariffs;
  const check = <span aria-hidden="true">{onboardingChoicesText.check}</span>;
  return (
    <div className="v-ob-plans">
      <div className="v-ob-plans-row">
        <div className="v-ob-plan" data-plan="free">
          <div className="v-ob-plan-heading">
            <h2>{cuentaText.planNames.free}</h2>
          </div>
          <p>
            {check}
            {cuentaText.freePlan}
          </p>
          <p>
            {check}
            {cuentaText.freeHelp}
          </p>
        </div>
        <div className="v-ob-plan" data-plan="pro">
          <div className="v-ob-plan-heading">
            <img src={pro} alt={cuentaText.planNames.pro} aria-hidden="true" />
            <h2>{cuentaText.planNames.pro}</h2>
          </div>
          <div className="v-ob-plan-price">
            <strong>{`${proMonthly.price} ${proMonthly.per}`}</strong>
          </div>
          <p>{`o ${proAnnual.price} ${proAnnual.per}`}</p>
          <p>
            {check}
            {proMonthly.gets}
          </p>
          <Button
            className="v-ob-plan-select"
            aria-description={proDescription ?? text.externalPage}
            disabled={pending || proPending}
            onClick={onPro ?? onPrices}
          >
            {text.choosePro}
          </Button>
        </div>
      </div>
    </div>
  );
}
