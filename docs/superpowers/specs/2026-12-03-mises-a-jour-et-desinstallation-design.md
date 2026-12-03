# Mises à jour et désinstallation — conception

## Pourquoi

todown est donné tel quel (un dmg, un exe) à des testeurs qui ne sont pas développeurs. Aujourd'hui, une nouvelle version veut dire leur renvoyer un fichier et leur faire réinstaller l'app à la main. Le but : l'app voit seule qu'une version plus récente existe, la propose, et s'installe en un clic. Et quelqu'un qui ne veut plus de todown doit pouvoir tout retirer proprement, sur les 3 systèmes, sans chercher les fichiers laissés derrière.

## Objectifs

- Publier une version (dmg + exe) par une seule commande depuis le Mac.
- L'app d'une version publiée détecte seule une version plus récente, la propose avec des notes écrites pour les utilisateurs, la télécharge, vérifie qu'elle est intacte, remplace l'app et redémarre.
- « Plus tard » : la version refusée n'est plus reproposée automatiquement ; une version encore plus récente l'est.
- Désinstaller complètement todown depuis l'app, sur macOS, Windows et Linux.

## Non-objectifs

- Construire les versions sur GitHub Actions (approche B, possible plus tard sans toucher l'app).
- Signer ou notariser les binaires.
- Publier un binaire Linux : il ne se construit pas depuis le Mac (Wails a besoin de GTK/WebKit). Le code de mise à jour gère Linux si un fichier Linux est un jour publié ; en attendant, sur Linux, l'app ne trouve pas de fichier pour elle et ne propose rien.
- Mettre à jour une installation existante des premiers testeurs : ils réinstalleront la 0.1.0 à la main.

## Anti-objectifs (ce qui serait un échec même si ça marche)

- Une désinstallation qui touche un .mkv ou le dossier des films.
- Une mise à jour qui laisse l'utilisateur sans app (remplacement à moitié fait).
- Une app qui repropose la même version à chaque lancement après « Plus tard ».
- Des notes de version qui parlent de refactorisation, de tests ou de noms de fonctions.
- L'app de développement d'Arthur qui se met à jour depuis les releases au lieu de ses sources.

## Contraintes

- Le dépôt `abroudoux/todown` devient public (décision d'Arthur) : les releases se lisent sans jeton.
- Aucun secret dans le dépôt ni dans les binaires (inchangé).
- Logique en Go (`internal/…`), interface en français, pas de fichier texte à côté des binaires.
- Arthur pousse lui-même : le script de publication est lancé par lui.

## Approches considérées

- **A. Releases GitHub publiées depuis le Mac — retenue.** `scripts/release.sh` construit et publie la release avec `gh`. L'app lit la dernière release par l'API GitHub. Simple, réutilise `scripts/build.sh`, ne demande aucune infrastructure.
- **B. Releases construites par GitHub Actions.** Reproductible, mais demande des machines Mac et Windows dans la CI et les dépendances natives de Wails. Écartée pour l'instant ; passer de A à B ne change pas l'app.
- **C. Binaires dans `build/` sur `main`.** L'historique grossit de ~40 Mo par version, pas de numéro de version ni de notes. Écartée.

## Ce qui est décidé

### Versions et publication

- Première version publiée : **0.1.0** (`VERSION`).
- `scripts/release.sh` (Arthur le lance) :
  1. refuse si l'arbre de travail n'est pas propre, si le tag `v<VERSION>` existe déjà, ou si `docs/versions/<VERSION>.md` (les notes) manque ;
  2. construit avec la version exacte `<VERSION>` (sans `-dev.<horodatage>`) : `todown.dmg` et `todown.exe` ;
  3. calcule `SHA256SUMS` ;
  4. crée le tag `v<VERSION>` et la release GitHub avec les 3 fichiers et les notes comme description (`gh release create`).
- `scripts/build.sh` reste l'outil du quotidien (versions `-dev.<horodatage>`, `--install`).
- Les binaires sortent du dépôt : `build/` est ignoré par Git, les fichiers suivis (`todown.dmg`, `todown.exe`, `todown.dmg.zip`) sont retirés. On télécharge todown depuis la page Releases.

### Notes de version

- Un fichier par version, `docs/versions/<VERSION>.md`, en français, adressé aux utilisateurs : les nouveautés qu'ils remarqueront et les problèmes réglés qu'ils ont pu voir. Rien d'interne.
- L'app affiche la description de la release (texte, listes à puces) dans la fenêtre de mise à jour.

### Détection

- Seule une version publiée (`version.IsRelease`) vérifie les mises à jour. Une version de développement ne le fait jamais.
- Vérification au lancement de l'app, puis toutes les 24 h tant qu'elle est ouverte. Requête : `GET https://api.github.com/repos/abroudoux/todown/releases/latest` (sans jeton ; une erreur réseau est silencieuse).
- Une version est proposée si elle est plus récente (`version.Compare`), qu'un fichier pour ce système y figure (`todown.dmg` sur macOS, `todown.exe` sur Windows) et qu'elle n'est pas la version mise de côté.
- Proposition : une fenêtre « todown 0.2.0 est disponible » avec les notes, et deux boutons : « Mettre à jour » et « Plus tard ».
- « Plus tard » enregistre la version dans la configuration (`update_skipped`). La vérification automatique ne repropose plus cette version ; une version plus récente l'est.
- Réglages : une ligne « Version 0.1.0 » et un bouton « Rechercher une mise à jour ». La vérification manuelle propose aussi la version mise de côté.

### Installation d'une mise à jour

Commun : téléchargement dans un dossier temporaire sur le même disque que l'app, avec progression affichée, puis vérification de l'empreinte SHA-256 par rapport à `SHA256SUMS`. Si l'empreinte ne correspond pas, la mise à jour s'arrête et l'app reste intacte.

- **macOS** : le bundle courant est déduit de l'exécutable (`…/todown.app/Contents/MacOS/todown`). Le dmg est monté (`hdiutil attach -nobrowse -readonly`), `todown.app` est copié à côté du bundle courant (`ditto`), puis le dmg est démonté. L'ancien bundle est renommé, le nouveau prend sa place, l'ancien est supprimé, puis le nouveau est lancé (`open -n`) et l'app actuelle quitte. Si le dossier de l'app n'est pas modifiable, l'app le dit et ouvre le dmg pour une installation à la main.
- **Windows** : le nouvel exe est écrit à côté (`todown.exe.new`). L'exe en cours est renommé `todown.exe.old` (Windows l'autorise même en cours d'exécution), le nouveau prend son nom, est lancé, et l'app quitte. Au démarrage, l'app supprime un `todown.exe.old` restant.
- **Linux** (si un fichier est publié) : remplacement par renommage atomique, relance.
- L'hôte (`todown __serve`) de l'ancienne version est arrêté par le mécanisme existant : la nouvelle app exige sa version (`client.RequireVersion`) et arrête un hôte plus ancien.
- Un fichier téléchargé par l'app n'est pas marqué « venu d'Internet » : pas d'avertissement Gatekeeper ou SmartScreen lors d'une mise à jour.

### Désinstallation

- Réglages → « Désinstaller todown… ». Une confirmation liste ce qui sera retiré et dit clairement : **tes films (.mkv) et leur dossier sont gardés.**
- Ce qui est retiré :
  - les téléchargements en cours : les torrents suivis par todown sont retirés du moteur (Transmission ou intégré) avec leurs fichiers bruts, ainsi que les dossiers de téléchargement bruts laissés vides ;
  - l'hôte arrêté ;
  - macOS : l'agent de relance (launchd) s'il existe ;
  - l'enregistrement des liens `todown://` : clés `HKCU\Software\Classes\todown` (Windows), `todown-url.desktop` et l'association `x-scheme-handler/todown` (Linux) ; sur macOS il part avec l'app ;
  - les identifiants : clé API, compte OpenSubtitles, identifiants Transmission (trousseau et fichier) ;
  - les dossiers de todown : configuration, données (dont ffmpeg/ffprobe téléchargés), état ;
  - la commande `~/.local/bin/todown` si c'est un lien vers cette app ;
  - l'app elle-même, en dernier : macOS et Linux la suppriment directement puis quittent ; Windows lance une commande cachée qui supprime l'exe quelques secondes après la fermeture.
- Ce qui reste : les films et leur dossier, Transmission lui-même (installé par l'utilisateur), les sources d'une installation de développement.
- En ligne de commande : `todown uninstall` fait la même désinstallation complète, après une confirmation tapée. L'ancien rôle de `uninstall` (retirer l'agent de relance) en fait partie.

## Laissé au constructeur

- Le découpage en paquets (`internal/update`, `internal/uninstall` proposés) et les noms.
- Le format exact de la fenêtre de mise à jour et de la confirmation de désinstallation, dans le style des fenêtres existantes.
- Le rendu des notes (texte simple avec listes à puces suffit).
- Les tests : les étapes système (hdiutil, registre, renommages) derrière des fonctions remplaçables, testées sur un faux bundle dans un dossier temporaire ; la sélection de version et « Plus tard » en tests unitaires.

## Appels faits par Claude (à vérifier)

- Vérification au lancement + toutes les 24 h.
- `build/` sort du dépôt ; la page Releases remplace les fichiers commités.
- Notes dans `docs/versions/<VERSION>.md`, exigées par le script de publication.
- La désinstallation retire aussi les téléchargements en cours (fichiers bruts), garde Transmission.
- `todown uninstall` devient la désinstallation complète.
- Pas de binaire Linux publié pour l'instant.
