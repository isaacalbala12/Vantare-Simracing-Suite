// Las piezas de la maqueta A, una sola versión de cada una. Una sección nueva
// se compone solo con esto. Los controles son los de siempre: dentro de `Page`
// (clase `h`) toman el aspecto nuevo.
//   Botón principal: <Button variant="primary">, uno por pantalla: lanza o confirma.
//   Botón fuerte sin rojo: variant="strong" · normal: neutral · suave: ghost.
//   Pestañas de sección: SectionChrome tabs. Dentro de un panel: Segmented.
//   Aviso: Callout (en la página) o useToastManager (pasajero).
export { Button, IconButton } from "../Button";
export { Avatar, Callout, Keycap, Progress } from "../Data";
export { Input, SearchInput, Segmented, Select, Switch } from "../Forms";
export { useToastManager } from "../Layers";
export { Fill, FillMark } from "./Fill";
export { MenuButton, type MenuEntry } from "./Menu";
export { Page, PageHead, Panel, Section, Split } from "./Page";
export { Row, type RowTone } from "./Row";
export { Empty, Failure, Loading } from "./State";
