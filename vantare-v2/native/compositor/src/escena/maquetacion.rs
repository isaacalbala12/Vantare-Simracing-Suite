//! Ejecución del programa tipado: ámbitos prestados y flexbox, sin resolver JSON de
//! diseño. El árbol se conserva de una foto a otra y solo se rehace lo que cambia.
use super::{
    ErrorModelo, Medidor,
    capas::{self, Dibujo, Fuente, Pintura},
    trazos::{Figura, Pluma, TOPE_GROSOR, Traza},
};
use crate::receta::{
    Programa,
    programa::{
        Aparicion, Bucle, Campo, Campos, Condicion, Contenido, Contexto, EstiloBase, NOMBRES,
        NodoPrograma, PROPIEDADES, Pintadas, REPOSO, Sombra, Texto, Transiciones, cambios,
        numero_modelo,
    },
};
use serde_json::Value;
use std::{borrow::Cow, rc::Rc, sync::Arc};
use taffy::{prelude::*, style::ExpandedDimension};

#[derive(Clone, Debug, PartialEq, Eq, PartialOrd, Ord)]
pub(crate) enum ParteClave {
    Nodo(u16),
    Fila(Arc<str>),
}
#[derive(Clone, Debug, PartialEq, Eq, PartialOrd, Ord)]
pub(crate) struct Clave(pub Rc<[ParteClave]>);
impl Clave {
    fn hija(&self, partes: &[ParteClave]) -> Self {
        Self(self.0.iter().chain(partes).cloned().collect())
    }
    /// La fila de la que sale, si es la plantilla de una lista.
    fn fila(&self) -> Option<&str> {
        match self.0.iter().rev().nth(1) {
            Some(ParteClave::Fila(f)) => Some(f),
            _ => None,
        }
    }
}
#[derive(Clone, Debug, PartialEq)]
pub(crate) struct Plano {
    pub clave: Clave,
    pub padre: Option<Clave>,
    pub puntero: Arc<str>,
    pub rect: capas::Rect,
    pub dibujos: Arc<[Dibujo]>,
    pub origenes: Arc<[(u16, u8)]>,
    pub pintadas: Arc<[Arc<Pintadas>]>,
    pub valores: [f32; PROPIEDADES.len()],
    /// Las esquinas de la caja a la que se recorta, con lo que lleva dentro.
    pub recorte: Option<[f32; 4]>,
    pub visible: bool,
    pub transiciones: Arc<Transiciones>,
    pub entrada: Option<Arc<Aparicion>>,
    pub salida: Option<Arc<Aparicion>>,
    pub movimiento: Option<crate::receta::Transicion>,
    pub bucle: Option<Arc<Bucle>>,
}
/// Lo que un nodo saca del modelo, ya resuelto.
struct Expandido {
    texto: Option<(String, Fuente, capas::Color)>,
    trazado: Trazado,
    fondo: Option<Pintura>,
    borde: Option<(f32, Pintura)>,
    radios: [f32; 4],
    sombra: Option<Sombra>,
    alineacion: capas::Alineacion,
    visible: bool,
    bucle: Option<Arc<Bucle>>,
    valores: [f32; PROPIEDADES.len()],
}
/// Un nodo de la foto anterior. Recuerda qué campos leyó: si ninguno cambia, ni
/// él ni lo que tiene debajo se vuelve a mirar.
struct Nodo {
    clave: Clave,
    layout: NodeId,
    /// `None`: recién creado.
    expandido: Option<Expandido>,
    hijos: Vec<Self>,
    leido: Campos,
    /// Lo leído por él y por todo lo que tiene debajo.
    debajo: Campos,
    /// Dónde cayó dentro de su capa, y el relleno a izquierda y derecha.
    rect: capas::Rect,
    hueco: (f32, f32),
    /// Se ha vuelto a expandir (si es una capa: hay que volver a dibujarla).
    sucio: bool,
    plano: Option<Rc<Plano>>,
}
/// Contenido vectorial ya leído del modelo.
enum Trazado {
    Nada,
    Figura(Arc<Figura>),
    Traza(Arc<Traza>),
}
/// Estilo con sus estados, bucle activo y si se ve.
type EstadoNodo<'n> = (Cow<'n, EstiloBase>, Option<Arc<Bucle>>, bool);
/// El modelo nuevo y el anterior, con los campos que cambian de uno a otro.
struct Fotos<'a> {
    nueva: Contexto<'a>,
    vieja: Option<Contexto<'a>>,
    cambian: Campos,
}
impl Fotos<'_> {
    fn toca(&self, leido: Campos) -> bool {
        leido[0] & self.cambian[0] != 0 || leido[1] & self.cambian[1] != 0
    }
}
/// El árbol ya maquetado de una escena. Vive de una foto a otra y solo rehace lo
/// que cambia; guarda lo que hay en pantalla y nada más.
pub(crate) struct Maqueta {
    tree: TaffyTree<Size<f32>>,
    raiz: Nodo,
    /// Una por capa, de abajo arriba. La que no cambia es la misma `Rc`.
    pub planos: Vec<Rc<Plano>>,
}
impl Maqueta {
    #[cfg(test)]
    pub fn nodos(&self) -> usize {
        self.tree.total_node_count()
    }
    /// `previa` es la maqueta del modelo `antes` con este mismo programa. Lo que
    /// falle con ella se intenta desde cero: manda siempre lo que dé de cero.
    pub fn al_dia(
        previa: Option<(Self, &Value)>,
        p: &Programa,
        modelo: &Value,
        medidor: &dyn Medidor,
    ) -> Result<Self, ErrorModelo> {
        if let Some((mut m, antes)) = previa
            && m.poner(p, Some(antes), modelo, medidor).is_ok()
        {
            return Ok(m);
        }
        // Sin redondeo a píxel: como GPUI, el texto que sigue a otro empieza donde
        // acaba el anterior (con decimales); la plataforma ajusta las superficies.
        let mut tree = TaffyTree::new();
        tree.disable_rounding();
        let clave = Clave([ParteClave::Nodo(p.datos.raiz.id)].into());
        let raiz = nuevo(&mut tree, &p.datos.raiz, clave)?;
        let mut m = Self {
            tree,
            raiz,
            planos: Vec::new(),
        };
        m.poner(p, None, modelo, medidor)?;
        Ok(m)
    }
    fn poner(
        &mut self,
        p: &Programa,
        antes: Option<&Value>,
        modelo: &Value,
        medidor: &dyn Medidor,
    ) -> Result<(), ErrorModelo> {
        p.datos.contrato.validar(antes, modelo)?;
        let mut fotos = Fotos {
            nueva: Contexto::nuevo(modelo),
            vieja: antes.map(Contexto::nuevo),
            cambian: [antes.map_or(Campo::MAX, |a| cambios(a, modelo)), 0],
        };
        let raiz = &p.datos.raiz;
        let mut e = Expansion {
            medidor,
            tree: &mut self.tree,
        };
        e.nodo(raiz, &mut fotos, &mut self.raiz, p.datos.visible.as_ref())?;
        e.tree
            .compute_layout_with_measure(
                self.raiz.layout,
                Size {
                    width: AvailableSpace::MaxContent,
                    height: AvailableSpace::MaxContent,
                },
                |entrada, _, contexto, estilo| {
                    taffy::compute_leaf_layout(
                        entrada,
                        estilo,
                        |_, _| 0.0,
                        |conocido, disponible| {
                            let medido = match contexto {
                                Some(v) => *v,
                                None => Size {
                                    width: 0.0,
                                    height: 0.0,
                                },
                            };
                            let ancho = match disponible.width {
                                AvailableSpace::Definite(v) => medido.width.min(v),
                                AvailableSpace::MinContent => 0.0,
                                AvailableSpace::MaxContent => medido.width,
                            };
                            Size {
                                width: conocido.width.unwrap_or(ancho),
                                height: conocido.height.unwrap_or(medido.height),
                            }
                        },
                    )
                },
            )
            .map_err(|_| ErrorModelo::layout("/raiz"))?;
        e.situar(raiz, &mut self.raiz, (0.0, 0.0))?;
        self.planos.clear();
        planos(raiz, raiz, &mut self.raiz, None, &mut self.planos)
    }
}
fn nuevo(
    tree: &mut TaffyTree<Size<f32>>,
    n: &NodoPrograma,
    clave: Clave,
) -> Result<Nodo, ErrorModelo> {
    if tree.total_node_count() >= 4096 {
        return Err(ErrorModelo::limite(&n.puntero));
    }
    Ok(Nodo {
        clave,
        layout: tree
            .new_leaf(n.base.layout.clone())
            .map_err(|_| ErrorModelo::layout(&n.puntero))?,
        expandido: None,
        hijos: Vec::new(),
        leido: [0; 2],
        debajo: [0; 2],
        rect: capas::Rect {
            x: 0.0,
            y: 0.0,
            ancho: 0.0,
            alto: 0.0,
        },
        hueco: (0.0, 0.0),
        sucio: true,
        plano: None,
    })
}
/// El programa del hijo `i`: en una lista, todos salen de la plantilla.
fn programa_de(n: &NodoPrograma, i: usize) -> Option<&NodoPrograma> {
    match &n.contenido {
        Contenido::Caja(nodos) => nodos.get(i),
        Contenido::Lista { plantilla, .. } => Some(plantilla),
        _ => None,
    }
}
struct Expansion<'a> {
    medidor: &'a dyn Medidor,
    tree: &'a mut TaffyTree<Size<f32>>,
}
impl Expansion<'_> {
    /// Pone al día un nodo y lo que tiene debajo.
    fn nodo(
        &mut self,
        n: &NodoPrograma,
        f: &mut Fotos<'_>,
        nodo: &mut Nodo,
        visible_raiz: Option<&Condicion>,
    ) -> Result<(), ErrorModelo> {
        let estrena = nodo.expandido.is_none();
        if !estrena && !f.toca(nodo.debajo) {
            f.nueva.anotar(nodo.debajo);
            return Ok(());
        }
        let fuera = f.nueva.leido.replace([0; 2]);
        if estrena || f.toca(nodo.leido) {
            let expandido = self.expandir(n, &f.nueva, nodo, visible_raiz)?;
            nodo.expandido = Some(expandido);
            nodo.sucio = true;
            nodo.leido = f.nueva.leido.get();
        } else {
            f.nueva.anotar(nodo.leido);
        }
        match &n.contenido {
            Contenido::Caja(nodos) => {
                if estrena {
                    for h in nodos {
                        let clave = nodo.clave.hija(&[ParteClave::Nodo(h.id)]);
                        nodo.hijos.push(nuevo(self.tree, h, clave)?);
                    }
                    self.colgar(n, nodo)?;
                }
                for (h, hijo) in nodos.iter().zip(&mut nodo.hijos) {
                    self.nodo(h, f, hijo, None)?;
                }
            }
            Contenido::Lista { .. } => self.lista(n, f, nodo)?,
            _ => {}
        }
        nodo.debajo = f.nueva.leido.get();
        f.nueva.anotar(fuera);
        Ok(())
    }
    fn colgar(&mut self, n: &NodoPrograma, nodo: &Nodo) -> Result<(), ErrorModelo> {
        let hijos: Vec<_> = nodo.hijos.iter().map(|h| h.layout).collect();
        self.tree
            .set_children(nodo.layout, &hijos)
            .map_err(|_| ErrorModelo::layout(&n.puntero))
    }
    fn expandir(
        &mut self,
        n: &NodoPrograma,
        c: &Contexto<'_>,
        nodo: &Nodo,
        visible_raiz: Option<&Condicion>,
    ) -> Result<Expandido, ErrorModelo> {
        let (mut estilo, bucle, visible) = Self::estado(n, c, visible_raiz)?;
        if let Some(r) = &estilo.ancho {
            let p = format_args!("{}/estilo/ancho", n.puntero);
            let ancho = numero_modelo(r.leer(c, p)?, p)?;
            if ancho < 0.0 {
                return Err(ErrorModelo::enlace(&p.to_string()));
            }
            estilo.to_mut().layout.size.width = Dimension::length(ancho);
        }
        let mut valores = REPOSO;
        for (i, v) in estilo.valores.iter().enumerate() {
            valores[i] = v.evaluar(c, format_args!("{}/estilo/{}", n.puntero, NOMBRES[i]))?;
        }
        if !(0.0..=1.0).contains(&valores[0]) {
            return Err(ErrorModelo::enlace(&format!(
                "{}/estilo/opacidad",
                n.puntero
            )));
        }
        if valores[5] < 0.0 {
            return Err(ErrorModelo::enlace(&format!("{}/estilo/largo", n.puntero)));
        }
        if !visible {
            valores[0] = 0.0;
        }
        let mut texto = None;
        let mut trazado = Trazado::Nada;
        match &n.contenido {
            Contenido::Texto(t) => texto = Some(Self::texto(n, t, &estilo, c)?),
            Contenido::Caja(_)
            | Contenido::Trazo(_)
            | Contenido::Barra(_)
            | Contenido::Imagen(_)
            | Contenido::Lista { .. } => {}
            Contenido::Figura(f) => {
                if let Some(f) = f.evaluar(c, &*n.puntero)? {
                    trazado = Trazado::Figura(f);
                }
            }
            Contenido::Traza(t) => trazado = Trazado::Traza(t.evaluar(c, &*n.puntero)?),
        }
        let fondo = estilo
            .fondo
            .as_ref()
            .map(|v| v.evaluar(c, format_args!("{}/estilo/fondo", n.puntero)))
            .transpose()?;
        let borde = estilo
            .borde
            .as_ref()
            .map(|(ancho, v)| {
                v.evaluar(c, format_args!("{}/estilo/borde/color", n.puntero))
                    .map(|color| (*ancho, Pintura::Solido(color)))
            })
            .transpose()?;
        let mal = |_| ErrorModelo::layout(&n.puntero);
        if self.tree.style(nodo.layout).map_err(mal)? != &estilo.layout {
            self.tree
                .set_style(nodo.layout, estilo.layout.clone())
                .map_err(mal)?;
        }
        if let Some((cadena, fuente, _)) = &texto {
            let medido = self.medir(n, nodo, &estilo.layout, cadena, fuente)?;
            if self.tree.get_node_context(nodo.layout) != Some(&medido) {
                self.tree
                    .set_node_context(nodo.layout, Some(medido))
                    .map_err(mal)?;
            }
        }
        Ok(Expandido {
            texto,
            trazado,
            fondo,
            borde,
            radios: estilo.radios,
            sombra: estilo.sombra,
            alineacion: estilo.alineacion,
            visible,
            bucle,
            valores,
        })
    }
    /// Lo que mide un texto. Con ancho fijo solo cuenta el alto, que es el de su
    /// letra: con la misma, el de antes.
    fn medir(
        &self,
        n: &NodoPrograma,
        nodo: &Nodo,
        estilo: &Style,
        cadena: &str,
        fuente: &Fuente,
    ) -> Result<Size<f32>, ErrorModelo> {
        let fijo = matches!(estilo.size.width.expand(), ExpandedDimension::Length(_));
        if let Some((antes, letra, _)) = nodo.expandido.as_ref().and_then(|e| e.texto.as_ref())
            && letra == fuente
            && let Some(medido) = self.tree.get_node_context(nodo.layout)
        {
            if fijo {
                return Ok(Size {
                    width: 0.0,
                    ..*medido
                });
            }
            // Un ancho que era fijo no se llegó a medir: solo vale si no es cero.
            if antes == cadena && medido.width > 0.0 {
                return Ok(*medido);
            }
        }
        let (ancho, alto) = self.medidor.medir(cadena, fuente);
        if !ancho.is_finite()
            || !alto.is_finite()
            || !(0.0..=1_000_000.0).contains(&ancho)
            || !(0.0..=1_000_000.0).contains(&alto)
        {
            return Err(ErrorModelo::layout(&format!("{}/texto", n.puntero)));
        }
        Ok(Size {
            width: if fijo { 0.0 } else { ancho },
            height: alto,
        })
    }
    fn estado<'n>(
        n: &'n NodoPrograma,
        c: &Contexto<'_>,
        visible_raiz: Option<&Condicion>,
    ) -> Result<EstadoNodo<'n>, ErrorModelo> {
        let mut estilo = Cow::Borrowed(&n.base);
        let mut bucle = n.bucle.clone();
        for e in &n.estados {
            if e.condicion
                .evaluar(c, format_args!("{}/estados/cuando", n.puntero))?
            {
                for cambio in &e.cambios {
                    cambio.aplicar(estilo.to_mut());
                }
                if e.bucle.is_some() {
                    bucle.clone_from(&e.bucle);
                }
            }
        }
        let mut visible = true;
        if let Some(v) = visible_raiz {
            visible = v.evaluar(c, "/visible")?;
        }
        if let Some(v) = &n.visible {
            visible &= v.evaluar(c, format_args!("{}/visible", n.puntero))?;
        }
        if !visible {
            bucle = None;
        }
        if let Some(b) = &bucle
            && let Some(cuando) = &b.cuando
            && !cuando.evaluar(c, format_args!("{}/bucle/cuando", n.puntero))?
        {
            bucle = None;
        }
        Ok((estilo, bucle, visible))
    }
    fn texto(
        n: &NodoPrograma,
        t: &Texto,
        estilo: &EstiloBase,
        c: &Contexto<'_>,
    ) -> Result<(String, Fuente, capas::Color), ErrorModelo> {
        let mut cadena = t.evaluar(c, format_args!("{}/texto", n.puntero))?;
        let fuente = estilo
            .fuente
            .as_ref()
            .map_or(&t.fuente, |v| v)
            .evaluar(c, format_args!("{}/estilo/tipo", n.puntero))?;
        let color = estilo
            .color
            .as_ref()
            .map_or(&t.color, |v| v)
            .evaluar(c, format_args!("{}/estilo/color", n.puntero))?;
        if fuente.mayusculas {
            cadena = cadena.to_uppercase();
        }
        if cadena.chars().count() > 256 {
            return Err(ErrorModelo::limite(&format!("{}/texto", n.puntero)));
        }
        Ok((cadena, fuente, color))
    }
    /// Empareja cada elemento con el nodo que tenía, por su clave, y solo entra
    /// en los que han cambiado.
    fn lista(
        &mut self,
        n: &NodoPrograma,
        f: &mut Fotos<'_>,
        nodo: &mut Nodo,
    ) -> Result<(), ErrorModelo> {
        let Contenido::Lista {
            de,
            clave: campo_clave,
            plantilla,
        } = &n.contenido
        else {
            return Ok(());
        };
        let lista = de
            .leer(&f.nueva, format_args!("{}/de", n.puntero))?
            .as_array()
            .ok_or_else(|| ErrorModelo::enlace(&format!("{}/de", n.puntero)))?;
        if lista.len() > 128 {
            return Err(ErrorModelo::limite(&format!("{}/de", n.puntero)));
        }
        // Los nodos van en el orden de la lista anterior.
        let vieja = match &f.vieja {
            Some(v) if !nodo.hijos.is_empty() => de.leer(v, "")?.as_array(),
            _ => None,
        };
        let mut previos: Vec<_> = std::mem::take(&mut nodo.hijos)
            .into_iter()
            .map(Some)
            .collect();
        let mut igual = previos.len() == lista.len();
        let mut claves = Vec::with_capacity(lista.len());
        for (i, fila) in lista.iter().enumerate() {
            let valor = fila
                .get(campo_clave)
                .ok_or_else(|| ErrorModelo::enlace(&format!("{}/clave", n.puntero)))?;
            let clave_fila: Cow<'_, str> = match valor {
                Value::String(s) => s.as_str().into(),
                Value::Number(n) => n.to_string().into(),
                _ => return Err(ErrorModelo::enlace(&format!("{}/clave", n.puntero))),
            };
            let suyo = |p: &Option<Nodo>| {
                p.as_ref()
                    .is_some_and(|p| p.clave.fila() == Some(&*clave_fila))
            };
            let donde = if previos.get(i).is_some_and(suyo) {
                Some(i)
            } else {
                igual = false;
                previos.iter().position(suyo)
            };
            let anterior = donde.and_then(|j| Some((previos[j].take()?, vieja?.get(j)?)));
            let cambian = f.cambian[1];
            let hijo = if let Some((mut hijo, antes)) = anterior {
                f.cambian[1] |= cambios(antes, fila);
                if let Some(v) = &mut f.vieja {
                    v.ambitos.push(antes);
                }
                f.nueva.ambitos.push(fila);
                let hecho = self.nodo(plantilla, f, &mut hijo, None);
                f.nueva.ambitos.pop();
                if let Some(v) = &mut f.vieja {
                    v.ambitos.pop();
                }
                hecho.map(|()| hijo)
            } else {
                let partes = [
                    ParteClave::Fila(Arc::from(&*clave_fila)),
                    ParteClave::Nodo(plantilla.id),
                ];
                let mut hijo = nuevo(self.tree, plantilla, nodo.clave.hija(&partes))?;
                f.nueva.ambitos.push(fila);
                let hecho = self.nodo(plantilla, f, &mut hijo, None);
                f.nueva.ambitos.pop();
                hecho.map(|()| hijo)
            };
            f.cambian[1] = cambian;
            nodo.hijos.push(hijo?);
            claves.push(clave_fila);
        }
        if !igual {
            // Con las mismas claves de antes no puede haber dos iguales.
            claves.sort_unstable();
            if claves.windows(2).any(|par| par[0] == par[1]) {
                return Err(ErrorModelo::identidad(&format!("{}/clave", n.puntero)));
            }
            for sobra in previos.into_iter().flatten() {
                self.soltar(sobra)
                    .map_err(|_| ErrorModelo::layout(&n.puntero))?;
            }
            self.colgar(n, nodo)?;
        }
        Ok(())
    }
    fn soltar(&mut self, nodo: Nodo) -> taffy::TaffyResult<()> {
        self.tree.remove(nodo.layout)?;
        nodo.hijos.into_iter().try_for_each(|h| self.soltar(h))
    }
    /// Anota dónde cae cada nodo. Devuelve si su capa tiene que volver a dibujarse.
    fn situar(
        &self,
        n: &NodoPrograma,
        nodo: &mut Nodo,
        offset: (f32, f32),
    ) -> Result<bool, ErrorModelo> {
        let layout = self
            .tree
            .layout(nodo.layout)
            .map_err(|_| ErrorModelo::layout(&n.puntero))?;
        let rect = capas::Rect {
            x: offset.0 + layout.location.x,
            y: offset.1 + layout.location.y,
            ancho: layout.size.width,
            alto: layout.size.height,
        };
        if [rect.x, rect.y, rect.ancho, rect.alto]
            .iter()
            .any(|v| !v.is_finite() || v.abs() > 1_000_000.0)
        {
            return Err(ErrorModelo::layout(&n.puntero));
        }
        let hueco = (layout.padding.left, layout.padding.right);
        let mut sucio = nodo.sucio
            || dentro(n, rect) != dentro(n, nodo.rect)
            || hueco.0.to_bits() != nodo.hueco.0.to_bits()
            || hueco.1.to_bits() != nodo.hueco.1.to_bits();
        (nodo.rect, nodo.hueco) = (rect, hueco);
        let local = dentro(n, rect);
        for (i, hijo) in nodo.hijos.iter_mut().enumerate() {
            if let Some(h) = programa_de(n, i) {
                let suyo = self.situar(h, hijo, (local.x, local.y))?;
                sucio |= suyo && !h.capa;
            }
        }
        nodo.sucio = sucio && n.capa;
        Ok(sucio)
    }
}
/// El sitio de un nodo en su capa; el de la propia capa, en su origen.
fn dentro(n: &NodoPrograma, rect: capas::Rect) -> capas::Rect {
    let (x, y) = if n.capa { (0.0, 0.0) } else { (rect.x, rect.y) };
    capas::Rect { x, y, ..rect }
}
/// Las capas, de abajo arriba; `aparece` es el nodo del que salen su entrada, su
/// salida y su movimiento (en una lista, la lista).
fn planos(
    n: &NodoPrograma,
    aparece: &NodoPrograma,
    nodo: &mut Nodo,
    padre: Option<&Clave>,
    salida: &mut Vec<Rc<Plano>>,
) -> Result<(), ErrorModelo> {
    if n.capa {
        if salida.len() >= super::MAX_CAPAS {
            return Err(ErrorModelo::limite(&n.puntero));
        }
        let plano = capa(n, aparece, nodo, padre)?;
        nodo.sucio = false;
        nodo.plano = Some(plano.clone());
        salida.push(plano);
    }
    let padre = if n.capa { Some(&nodo.clave) } else { padre };
    for (i, hijo) in nodo.hijos.iter_mut().enumerate() {
        if let Some(h) = programa_de(n, i) {
            let aparece = if matches!(n.contenido, Contenido::Lista { .. }) {
                n
            } else {
                h
            };
            planos(h, aparece, hijo, padre, salida)?;
        }
    }
    Ok(())
}
fn capa(
    n: &NodoPrograma,
    aparece: &NodoPrograma,
    nodo: &Nodo,
    padre: Option<&Clave>,
) -> Result<Rc<Plano>, ErrorModelo> {
    let Some(e) = &nodo.expandido else {
        return Err(ErrorModelo::layout(&n.puntero));
    };
    let antes = nodo.plano.as_ref().filter(|_| !nodo.sucio);
    let (dibujos, origenes, pintadas) = match antes {
        Some(p)
            if p.rect == nodo.rect
                && p.visible == e.visible
                && p.bucle == e.bucle
                && p.valores.map(f32::to_bits) == e.valores.map(f32::to_bits) =>
        {
            return Ok(p.clone());
        }
        Some(p) => (p.dibujos.clone(), p.origenes.clone(), p.pintadas.clone()),
        None => {
            let mut dibujado = Dibujado::default();
            dibujar(n, nodo, &mut dibujado)?;
            (dibujado.0.into(), dibujado.1.into(), dibujado.2.into())
        }
    };
    Ok(Rc::new(Plano {
        clave: nodo.clave.clone(),
        padre: padre.cloned(),
        puntero: n.puntero.clone(),
        rect: nodo.rect,
        dibujos,
        origenes,
        pintadas,
        valores: e.valores,
        recorte: n.recorta.then_some(e.radios),
        visible: e.visible,
        transiciones: n.transiciones.clone(),
        entrada: aparece.entrada.clone(),
        salida: aparece.salida.clone(),
        movimiento: aparece.movimiento,
        bucle: e.bucle.clone(),
    }))
}
/// Los dibujos de una capa, de qué nodo sale cada uno y sus transiciones.
type Dibujado = (Vec<Dibujo>, Vec<(u16, u8)>, Vec<Arc<Pintadas>>);
/// Este nodo y los de debajo que comparten su capa.
fn dibujar(n: &NodoPrograma, nodo: &Nodo, salida: &mut Dibujado) -> Result<(), ErrorModelo> {
    let desde = salida.0.len();
    if let Some(e) = &nodo.expandido {
        dibujos(n, e, dentro(n, nodo.rect), nodo.hueco, &mut salida.0)?;
    }
    for d in &salida.0[desde..] {
        let clase = match d {
            Dibujo::Rect { .. } => 0,
            Dibujo::Texto { .. } => 1,
            Dibujo::Sombra { .. } => 2,
            Dibujo::Recorte { .. } => 3,
            Dibujo::FinRecorte => 4,
            Dibujo::CapaD3d11 { .. } => 5,
            Dibujo::Trazo { .. } => 6,
            Dibujo::Figura { .. } => 7,
            Dibujo::Imagen { .. } => 8,
            Dibujo::Traza { .. } => 9,
            Dibujo::Barra { .. } => 10,
        };
        salida.1.push((n.id, clase));
        salida.2.push(n.transiciones.pintadas.clone());
    }
    for (i, hijo) in nodo.hijos.iter().enumerate() {
        if let Some(h) = programa_de(n, i).filter(|h| !h.capa) {
            dibujar(h, hijo, salida)?;
        }
    }
    Ok(())
}
/// `hueco`: el relleno a izquierda y derecha, que separa el texto del borde.
fn dibujos(
    programa: &NodoPrograma,
    n: &Expandido,
    rect: capas::Rect,
    hueco: (f32, f32),
    salida: &mut Vec<Dibujo>,
) -> Result<(), ErrorModelo> {
    // capas.rs: un dibujo siempre tiene área; una caja plegada o vacía no pinta nada.
    if rect.ancho <= 0.0 || rect.alto <= 0.0 {
        return Ok(());
    }
    if let Some(s) = n.sombra {
        salida.push(Dibujo::Sombra {
            rect,
            radios: n.radios,
            color: s.color,
            desenfoque: s.desenfoque,
            desplazamiento: s.desplazamiento,
        });
    }
    let fondo = n.fondo.clone();
    let borde = n.borde.clone();
    if let Contenido::Trazo(puntos) = &programa.contenido {
        if let Some(relleno) = fondo {
            salida.push(Dibujo::Trazo {
                rect,
                puntos: puntos.to_vec(),
                relleno,
            });
        }
    } else if let Contenido::Barra(crece) = &programa.contenido {
        if let Some(relleno) = fondo {
            salida.push(Dibujo::Barra {
                rect,
                radios: n.radios,
                relleno,
                crece: *crece,
            });
        }
    } else if let Contenido::Figura(f) = &programa.contenido {
        let borde = borde.filter(|(ancho, _)| *ancho > 0.0);
        if let Trazado::Figura(figura) = &n.trazado
            && (fondo.is_some() || borde.is_some())
        {
            salida.push(Dibujo::Figura {
                rect,
                figura: figura.clone(),
                relleno: fondo,
                borde: borde.map(|(ancho, p)| {
                    let ancho = ancho.min(TOPE_GROSOR);
                    (
                        Pluma {
                            ancho,
                            ..f.pluma.clone()
                        },
                        p,
                    )
                }),
            });
        }
    } else if let Contenido::Imagen(imagen) = &programa.contenido {
        salida.push(Dibujo::Imagen {
            rect,
            imagen: imagen.clone(),
        });
    } else if let Trazado::Traza(traza) = &n.trazado {
        // Su superficie es tan ancha como ella: sin esto pediría gigas.
        if rect.ancho > 4096.0 || rect.alto > 2048.0 {
            return Err(ErrorModelo::layout(&programa.puntero));
        }
        salida.push(Dibujo::Traza {
            rect,
            traza: traza.clone(),
        });
    } else if fondo.is_some() || borde.is_some() {
        salida.push(Dibujo::Rect {
            rect,
            radios: n.radios,
            relleno: fondo,
            borde,
        });
    }
    // Centrado y con el mismo relleno a los dos lados cae en el mismo sitio: si va
    // justo, mejor que use el relleno a que se corte.
    let hueco =
        if n.alineacion == capas::Alineacion::Centro && (hueco.0 - hueco.1).abs() < f32::EPSILON {
            (0.0, 0.0)
        } else {
            hueco
        };
    let caja = capas::Rect {
        x: rect.x + hueco.0,
        ancho: rect.ancho - hueco.0 - hueco.1,
        ..rect
    };
    if let Some((texto, fuente, color)) = n
        .texto
        .as_ref()
        .filter(|(t, _, _)| !t.is_empty() && caja.ancho > 0.0)
    {
        salida.push(Dibujo::Texto {
            caja,
            texto: texto.clone(),
            fuente: fuente.clone(),
            color: *color,
            alineacion: n.alineacion,
        });
    }
    Ok(())
}
