import { createTranslator } from '../../i18n';

const en = {
  engine: 'Description engine', engineDesc: 'Choose how game descriptions are enhanced. Your API key and model are preserved when switching.',
  local: 'Local AI', api: 'API · Hugging Face', localDesc: 'SmolLM2 360M · Q4_K_M · 271 MB model · CPU inference',
  automatic: 'Automatically enhance descriptions', automaticDesc: 'Generate only when opening a game. The original description stays visible while processing.',
  installed: 'Installed', notInstalled: 'Not installed', installing: 'Installing', running: 'Running', paused: 'Paused while gaming',
  install: 'Install local AI', remove: 'Remove local AI', stop: 'Unload from memory', cancel: 'Cancel installation',
  offline: 'Inference stays on your computer. Internet is needed only to download the model and runtime. Descriptions are generated in English.',
  pause: 'Pause while gaming', pauseDesc: 'Unload the engine before launching an emulator and suspend new generations while it runs.',
  threads: 'CPU threads', threadsDesc: 'Limit CPU use during inference.', idle: 'Unload after inactivity', idleDesc: 'Release the model from memory automatically.',
  seconds: '{{value}} seconds', processing: 'Enhancing description…',
  setup: 'Install local AI in Settings → AI to enhance this description.', configure: 'AI settings',
  unsupported: 'Local AI is unavailable on this computer. You can select API inference in Settings.',
  lowMemory: 'Not enough available memory for local inference. The original description is shown.',
  fallback: 'The original description is shown because a valid enhancement could not be generated.',
  noSource: 'There is not enough source information to safely enhance this description.',
  timeout: 'Local generation timed out. The original description is shown.',
  apiMissing: 'Configure your Hugging Face key to use API inference.',
  cache: 'Clear generated descriptions', removed: 'Local AI removed. API settings are preserved.',
} as const;
type Keys = keyof typeof en;
const pt: Record<Keys, string> = {
  engine: 'Motor de descrições', engineDesc: 'Escolha como aprimorar as descrições. A chave e o modelo da API são preservados ao trocar.',
  local: 'IA local', api: 'API · Hugging Face', localDesc: 'SmolLM2 360M · Q4_K_M · modelo de 271 MB · inferência na CPU',
  automatic: 'Aprimorar descrições automaticamente', automaticDesc: 'Gera apenas ao abrir um jogo. A descrição original permanece visível durante o processamento.',
  installed: 'Instalada', notInstalled: 'Não instalada', installing: 'Instalando', running: 'Em execução', paused: 'Pausada durante o jogo',
  install: 'Instalar IA local', remove: 'Remover IA local', stop: 'Liberar memória', cancel: 'Cancelar instalação',
  offline: 'A inferência acontece neste computador. A internet só é necessária para baixar o modelo e o motor. As descrições são geradas em inglês.',
  pause: 'Pausar durante jogos', pauseDesc: 'Encerra o motor antes de abrir um emulador e suspende novas gerações enquanto ele estiver em execução.',
  threads: 'Threads de CPU', threadsDesc: 'Limita o uso de CPU durante a inferência.', idle: 'Descarregar após inatividade', idleDesc: 'Libera automaticamente a memória usada pelo modelo.',
  seconds: '{{value}} segundos', processing: 'Aprimorando descrição…',
  setup: 'Instale a IA local em Configurações → IA para aprimorar esta descrição.', configure: 'Configurar IA',
  unsupported: 'A IA local não está disponível neste computador. Você pode selecionar a API nas configurações.',
  lowMemory: 'Não há memória livre suficiente para a IA local. A descrição original será exibida.',
  fallback: 'A descrição original será exibida porque não foi possível gerar um aprimoramento válido.',
  noSource: 'Não há informações de origem suficientes para aprimorar esta descrição com segurança.',
  timeout: 'A geração local excedeu o tempo limite. A descrição original será exibida.',
  apiMissing: 'Configure sua chave do Hugging Face para usar a IA por API.',
  cache: 'Limpar descrições geradas', removed: 'IA local removida. As configurações da API foram preservadas.',
};
const es: Record<Keys, string> = {
  engine: 'Motor de descripciones', engineDesc: 'Elige cómo mejorar las descripciones. La clave y el modelo de API se conservan al cambiar.',
  local: 'IA local', api: 'API · Hugging Face', localDesc: 'SmolLM2 360M · Q4_K_M · modelo de 271 MB · inferencia en CPU',
  automatic: 'Mejorar descripciones automáticamente', automaticDesc: 'Genera solo al abrir un juego. La descripción original sigue visible durante el procesamiento.',
  installed: 'Instalada', notInstalled: 'No instalada', installing: 'Instalando', running: 'En ejecución', paused: 'Pausada durante el juego',
  install: 'Instalar IA local', remove: 'Eliminar IA local', stop: 'Liberar memoria', cancel: 'Cancelar instalación',
  offline: 'La inferencia se realiza en tu ordenador. Solo se necesita internet para descargar el modelo y el motor. Las descripciones se generan en inglés.',
  pause: 'Pausar al jugar', pauseDesc: 'Cierra el motor antes de iniciar un emulador y suspende las generaciones mientras está en ejecución.',
  threads: 'Hilos de CPU', threadsDesc: 'Limita el uso de CPU durante la inferencia.', idle: 'Descargar tras inactividad', idleDesc: 'Libera automáticamente la memoria del modelo.',
  seconds: '{{value}} segundos', processing: 'Mejorando descripción…', setup: 'Instala la IA local en Configuración → IA para mejorar esta descripción.', configure: 'Configurar IA',
  unsupported: 'La IA local no está disponible en este ordenador. Puedes seleccionar la API en Configuración.', lowMemory: 'No hay suficiente memoria libre para la IA local. Se muestra la descripción original.',
  fallback: 'Se muestra la descripción original porque no se pudo generar una mejora válida.', noSource: 'No hay suficiente información de origen para mejorar esta descripción.', timeout: 'La generación local agotó el tiempo. Se muestra la descripción original.',
  apiMissing: 'Configura tu clave de Hugging Face para usar la API.', cache: 'Borrar descripciones generadas', removed: 'IA local eliminada. Se conservaron los ajustes de API.',
};
const de: Record<Keys, string> = {
  engine: 'Beschreibungsdienst', engineDesc: 'Wähle, wie Beschreibungen verbessert werden. API-Schlüssel und Modell bleiben beim Wechsel erhalten.',
  local: 'Lokale KI', api: 'API · Hugging Face', localDesc: 'SmolLM2 360M · Q4_K_M · 271-MB-Modell · CPU-Inferenz',
  automatic: 'Beschreibungen automatisch verbessern', automaticDesc: 'Nur beim Öffnen eines Spiels erzeugen. Die Originalbeschreibung bleibt während der Verarbeitung sichtbar.',
  installed: 'Installiert', notInstalled: 'Nicht installiert', installing: 'Wird installiert', running: 'Aktiv', paused: 'Während des Spiels pausiert',
  install: 'Lokale KI installieren', remove: 'Lokale KI entfernen', stop: 'Arbeitsspeicher freigeben', cancel: 'Installation abbrechen',
  offline: 'Die Inferenz erfolgt auf deinem Computer. Internet wird nur zum Herunterladen von Modell und Laufzeit benötigt. Beschreibungen werden auf Englisch erstellt.',
  pause: 'Während des Spielens pausieren', pauseDesc: 'Beendet den Dienst vor dem Emulatorstart und pausiert neue Anfragen während des Spielens.',
  threads: 'CPU-Threads', threadsDesc: 'Begrenzt die CPU-Nutzung während der Inferenz.', idle: 'Bei Inaktivität entladen', idleDesc: 'Gibt den Modellspeicher automatisch frei.',
  seconds: '{{value}} Sekunden', processing: 'Beschreibung wird verbessert…', setup: 'Installiere die lokale KI unter Einstellungen → KI.', configure: 'KI-Einstellungen',
  unsupported: 'Lokale KI ist auf diesem Computer nicht verfügbar. Du kannst die API in den Einstellungen wählen.', lowMemory: 'Nicht genug freier Speicher. Die Originalbeschreibung wird angezeigt.',
  fallback: 'Keine gültige Verbesserung verfügbar. Die Originalbeschreibung wird angezeigt.', noSource: 'Nicht genug Quelldaten für eine zuverlässige Verbesserung.', timeout: 'Zeitlimit der lokalen Generierung erreicht. Die Originalbeschreibung wird angezeigt.',
  apiMissing: 'Konfiguriere deinen Hugging-Face-Schlüssel für die API.', cache: 'Erzeugte Beschreibungen löschen', removed: 'Lokale KI entfernt. API-Einstellungen bleiben erhalten.',
};
export const { useT: useAIT } = createTranslator<Keys>({ en, 'pt-BR': pt, es, de });

export function reasonKey(reason?: string): Keys {
  switch (reason) {
    case 'not_installed': return 'setup';
    case 'paused': return 'paused';
    case 'low_memory': case 'low_total_memory': case 'memory_unknown': return 'lowMemory';
    case 'unsupported_platform': case 'disabled': return 'unsupported';
    case 'no_source': return 'noSource';
    case 'timeout': return 'timeout';
    default: return 'fallback';
  }
}
