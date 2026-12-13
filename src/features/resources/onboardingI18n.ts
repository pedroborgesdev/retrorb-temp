import { createTranslator, type LocaleDictionary } from '../../i18n';

const pt = {
  welcome: 'Bem-vindo ao Retrorb', welcomeText: 'Sua coleção de jogos, organizada em um só lugar. Vamos preparar tudo para você começar.', next: 'Prosseguir', back: 'Voltar',
  terms: 'Termos e condições', termsIntro: 'Leia os termos antes de continuar.',
  termsContent: 'O Retrorb é uma ferramenta de organização e acesso a fontes de terceiros. O usuário é responsável pelas buscas, pelo conteúdo que acessa, baixa ou utiliza e por verificar se possui os direitos ou autorizações necessários, incluindo direitos autorais e licenças. Use apenas conteúdo obtido de forma legal.',
  termsThird: 'Sites, arquivos, serviços e recursos de terceiros são independentes e podem mudar ou estar indisponíveis. O Retrorb não controla nem garante sua legalidade, qualidade, segurança, integridade ou disponibilidade. Downloads podem conter arquivos maliciosos; mantenha backups e proteções atualizados.',
  termsLiability: 'Na extensão permitida pela legislação aplicável, o desenvolvedor não se responsabiliza por conteúdo de terceiros, uso indevido, perda de dados, interrupções ou danos decorrentes do uso do aplicativo ou de fontes externas. O aplicativo é fornecido como está, sem garantia de funcionamento ininterrupto. Nada nestes termos exclui direitos ou responsabilidades que não possam ser afastados por lei.',
  termsAccept: 'Li e concordo com os termos e condições.', choose: 'Escolha os recursos', chooseText: 'A base LaunchBox é necessária. Os demais recursos são opcionais e podem ser instalados depois nas configurações.',
  ai: 'IA local para descrições', aiDesc: 'Instala um modelo local para gerar descrições de jogos. Requer espaço em disco e um computador compatível.', aiInstalledHint: 'O modelo local já está instalado. Não é necessário baixá-lo novamente.', incompatible: 'Seu computador não atende aos requisitos da IA local.',
  installing: 'Preparando seus recursos', installingText: 'Acompanhe a instalação. Isso pode levar alguns minutos.', done: 'Tudo está pronto!', doneText: 'O Retrorb está preparado para você começar.', start: 'Começar', retry: 'Tentar novamente', pending: 'Aguardando', completed: 'Concluído', failed: 'Falha na instalação', step: 'Etapa {{current}} de 5',
};
type Key = keyof typeof pt;
const messages: LocaleDictionary<Key> = {
  'pt-BR': pt,
  en: {
    welcome: 'Welcome to Retrorb', welcomeText: 'Your game collection, organized in one place. Let’s get everything ready.', next: 'Continue', back: 'Back',
    terms: 'Terms and conditions', termsIntro: 'Please read the terms before continuing.',
    termsContent: 'Retrorb is a tool for organizing and accessing third-party sources. You are responsible for your searches and for the content you access, download or use, and for ensuring you have any necessary rights or permissions, including copyright and licenses. Use only legally obtained content.',
    termsThird: 'Third-party sites, files, services and resources are independent and may change or become unavailable. Retrorb does not control or guarantee their legality, quality, security, integrity or availability. Downloads may contain malicious files; keep backups and protections up to date.',
    termsLiability: 'To the extent permitted by applicable law, the developer is not responsible for third-party content, misuse, data loss, interruptions or damages arising from use of the app or external sources. The app is provided as is, without a guarantee of uninterrupted operation. Nothing in these terms excludes rights or liabilities that cannot be excluded by law.',
    termsAccept: 'I have read and agree to the terms and conditions.', choose: 'Choose resources', chooseText: 'The LaunchBox database is required. Other resources are optional and can be installed later in settings.',
    ai: 'Local AI for descriptions', aiDesc: 'Installs a local model to generate game descriptions. Requires disk space and a compatible computer.', aiInstalledHint: 'The local model is already installed. No download is needed.', incompatible: 'Your computer does not meet the local AI requirements.',
    installing: 'Preparing your resources', installingText: 'Follow the installation progress. This may take a few minutes.', done: 'Everything is ready!', doneText: 'Retrorb is ready for you to get started.', start: 'Get started', retry: 'Try again', pending: 'Waiting', completed: 'Complete', failed: 'Installation failed', step: 'Step {{current}} of 5',
  },
  es: {
    welcome: 'Te damos la bienvenida a Retrorb', welcomeText: 'Tu colección de juegos, organizada en un solo lugar. Preparemos todo para empezar.', next: 'Continuar', back: 'Volver',
    terms: 'Términos y condiciones', termsIntro: 'Lee los términos antes de continuar.',
    termsContent: 'Retrorb es una herramienta para organizar y acceder a fuentes de terceros. El usuario es responsable de sus búsquedas y del contenido al que accede, descarga o utiliza, y de verificar que cuenta con los derechos o permisos necesarios, incluidos derechos de autor y licencias. Utiliza únicamente contenido obtenido legalmente.',
    termsThird: 'Los sitios, archivos, servicios y recursos de terceros son independientes y pueden cambiar o dejar de estar disponibles. Retrorb no controla ni garantiza su legalidad, calidad, seguridad, integridad o disponibilidad. Las descargas pueden contener archivos maliciosos; mantén copias de seguridad y protecciones actualizadas.',
    termsLiability: 'En la medida permitida por la legislación aplicable, el desarrollador no se responsabiliza del contenido de terceros, uso indebido, pérdida de datos, interrupciones o daños derivados del uso de la aplicación o de fuentes externas. La aplicación se proporciona tal cual, sin garantía de funcionamiento ininterrumpido. Estos términos no excluyen derechos ni responsabilidades que la ley no permita excluir.',
    termsAccept: 'He leído y acepto los términos y condiciones.', choose: 'Elige los recursos', chooseText: 'La base de LaunchBox es necesaria. Los demás recursos son opcionales y pueden instalarse más adelante en ajustes.',
    ai: 'IA local para descripciones', aiDesc: 'Instala un modelo local para generar descripciones de juegos. Requiere espacio en disco y un equipo compatible.', aiInstalledHint: 'El modelo local ya está instalado. No es necesario descargarlo de nuevo.', incompatible: 'Tu equipo no cumple los requisitos de la IA local.',
    installing: 'Preparando tus recursos', installingText: 'Sigue el progreso de la instalación. Puede tardar unos minutos.', done: '¡Todo está listo!', doneText: 'Retrorb está listo para empezar.', start: 'Empezar', retry: 'Reintentar', pending: 'En espera', completed: 'Completado', failed: 'Error de instalación', step: 'Paso {{current}} de 5',
  },
  de: {
    welcome: 'Willkommen bei Retrorb', welcomeText: 'Deine Spielesammlung an einem Ort. Lass uns alles für den Start vorbereiten.', next: 'Weiter', back: 'Zurück',
    terms: 'Nutzungsbedingungen', termsIntro: 'Bitte lies die Bedingungen, bevor du fortfährst.',
    termsContent: 'Retrorb ist ein Werkzeug zum Organisieren und Zugreifen auf Quellen Dritter. Du bist für deine Suche und für Inhalte verantwortlich, auf die du zugreifst, die du herunterlädst oder verwendest. Prüfe, ob du die erforderlichen Rechte und Genehmigungen einschließlich Urheberrechten und Lizenzen besitzt. Verwende nur rechtmäßig erhaltene Inhalte.',
    termsThird: 'Websites, Dateien, Dienste und Ressourcen Dritter sind unabhängig und können sich ändern oder nicht verfügbar sein. Retrorb kontrolliert oder garantiert weder ihre Rechtmäßigkeit noch ihre Qualität, Sicherheit, Integrität oder Verfügbarkeit. Downloads können schädliche Dateien enthalten; halte Backups und Schutzmaßnahmen aktuell.',
    termsLiability: 'Soweit gesetzlich zulässig, haftet der Entwickler nicht für Inhalte Dritter, Missbrauch, Datenverlust, Unterbrechungen oder Schäden durch die Nutzung der Anwendung oder externer Quellen. Die Anwendung wird ohne Garantie eines unterbrechungsfreien Betriebs bereitgestellt. Diese Bedingungen schließen keine Rechte oder Haftungen aus, die gesetzlich nicht ausgeschlossen werden dürfen.',
    termsAccept: 'Ich habe die Nutzungsbedingungen gelesen und stimme ihnen zu.', choose: 'Ressourcen auswählen', chooseText: 'Die LaunchBox-Datenbank ist erforderlich. Weitere Ressourcen sind optional und können später in den Einstellungen installiert werden.',
    ai: 'Lokale KI für Beschreibungen', aiDesc: 'Installiert ein lokales Modell für Spielbeschreibungen. Benötigt Speicherplatz und einen kompatiblen Computer.', aiInstalledHint: 'Das lokale Modell ist bereits installiert. Ein erneuter Download ist nicht erforderlich.', incompatible: 'Dein Computer erfüllt die Anforderungen für lokale KI nicht.',
    installing: 'Ressourcen werden vorbereitet', installingText: 'Verfolge den Installationsfortschritt. Dies kann einige Minuten dauern.', done: 'Alles ist bereit!', doneText: 'Retrorb ist bereit für deinen Start.', start: 'Loslegen', retry: 'Erneut versuchen', pending: 'Wartet', completed: 'Abgeschlossen', failed: 'Installation fehlgeschlagen', step: 'Schritt {{current}} von 5',
  },
};
export const { useT: useOnboardingT } = createTranslator(messages);
