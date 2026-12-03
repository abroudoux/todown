# Ouvrir un .torrent avec todown — conception

## Pourquoi

Arthur trouve des films hors de YTS (archive.org, autres sources) sous forme de fichiers .torrent. Aujourd'hui todown ne part que d'un lien Letterboxd : ces films lui échappent, ou sont téléchargés à la main sans .mkv ni sous-titres. Le but : clic droit sur un .torrent → « Ouvrir avec todown » (ou double-clic), et on arrive sur le flux habituel, avec le même résultat qu'un film YTS.

## Objectifs

- « Ouvrir avec todown » pour les fichiers .torrent sur macOS, Windows et Linux ; un .torrent ouvert pendant que todown tourne arrive dans l'app ouverte.
- La fenêtre d'ajout habituelle : le film reconnu (affiche, titre, année), le choix du dossier, « Télécharger ».
- Reconnaître le film par les métadonnées, y compris celles contenues dans le torrent (`.nfo`, `_meta.xml`).
- Un film seul : même résultat qu'un film YTS — `(Année) Titre - 1h57.mkv` avec sous-titres FR/EN synchronisés.
- Plusieurs vidéos (épisodes, parties) : un dossier `(Année) Titre`, et dedans un .mkv par vidéo, chacun avec ses sous-titres autant que possible.
- Règles de todown inchangées : pas de seed, envoi limité à 20 Ko/s, fichiers bruts supprimés après le .mkv, téléchargement sur le disque de destination, 10 Go gardés libres.

## Non-objectifs

- Ouvrir un lien magnet depuis le navigateur (un autre jour, même flux).
- Les séries TV au sens saisons/épisodes d'IMDb (S01E02) : traitées comme « plusieurs vidéos » d'un même titre, sans recherche par numéro d'épisode.
- Choisir à la main quelles vidéos du torrent télécharger.

## Anti-objectifs

- Un .torrent ouvert qui commence à télécharger les gros fichiers avant que l'utilisateur ait cliqué « Télécharger ».
- Une fenêtre d'ajout bloquée en attendant les métadonnées : elle s'affiche tout de suite et se complète.
- Un .mkv d'épisode écrasé par un autre parce qu'ils auraient le même nom.

## Contraintes

- Toute la logique en Go (`internal/…`), interface en français.
- Les deux moteurs (intégré, Transmission) doivent savoir ne télécharger que certains fichiers d'un torrent.
- Règle des sous-titres (décision d'Arthur) : sans sous-titres trouvés, le .mkv est créé quand même — pour un film seul comme pour un épisode. Seul un quota/refus OpenSubtitles fait attendre (règle existante).

## Approches considérées

- **Métadonnées du .torrent seulement** (nom, commentaire, IMDb dans le texte, API archive.org, nom de fichier) : moins de travail, mais rate les torrents dont l'info est dans un `.nfo`.
- **Métadonnées du .torrent + contenu (`.nfo`, `_meta.xml`) — retenue (choix d'Arthur, « B »).** Demande que les moteurs sachent télécharger d'abord les petits fichiers.
- **Toujours demander le lien Letterboxd** : zéro erreur mais une étape à chaque fois ; gardé comme correction possible, pas comme flux principal.

## Ce qui est décidé

### Ouvrir un .torrent

- macOS : `CFBundleDocumentTypes` dans l'Info.plist pour l'extension `torrent` (UTI `org.bittorrent.torrent`, rôle « Viewer »), reçu via l'événement Wails d'ouverture de fichier.
- Windows : `HKCU\Software\Classes\.torrent\OpenWithProgids` → ProgID `todown.torrent` (`shell\open\command` = `"<exe>" "%1"`), déclaré au lancement comme les liens `todown://`, retiré par la désinstallation. todown n'écrase pas l'application par défaut existante : il apparaît dans « Ouvrir avec ».
- Linux : `MimeType=application/x-bittorrent;` ajouté au `.desktop` existant, avec `%f`.
- Un chemin `.torrent` passé en argument (Windows, Linux, seconde instance) est reconnu comme un lien `todown://` l'est aujourd'hui et ouvre la fenêtre d'ajout.

### Reconnaître le film (dans cet ordre, le premier qui donne un IMDb gagne)

1. Identifiant IMDb (`tt` + 7 ou 8 chiffres) dans le nom ou le commentaire du .torrent.
2. Torrent archive.org (annonce `archive.org` ou nom de fichier `_meta.xml`) : `https://archive.org/metadata/<nom du torrent>` → titre, année, identifiant IMDb s'il y figure.
3. Contenu du torrent : les fichiers `.nfo`, `_meta.xml`, `.txt` de moins de 1 Mo sont téléchargés en premier (les vidéos restent non voulues), puis lus pour un identifiant IMDb, ou titre et année.
4. Titre et année tirés du nom du torrent, puis du plus gros fichier vidéo (`Titre.Annee.1080p…`, `Titre (Annee)`), cherchés sur YTS comme aujourd'hui.

Avec un IMDb : la page Letterboxd `https://letterboxd.com/imdb/<id>/` donne titre, année et affiche (comme un film ajouté par lien). Avec seulement titre et année : la recherche YTS existante donne l'IMDb.

La fenêtre d'ajout affiche tout de suite le résultat des étapes 1, 2 et 4, avec « Recherche d'informations dans le torrent… » pendant l'étape 3, puis se met à jour si elle trouve mieux (jusqu'à 30 s, ensuite on garde ce qu'on a). Toujours un champ « Ce n'est pas le bon film ? Colle le lien Letterboxd ». Sans rien de reconnu : le nom du torrent est affiché, le champ Letterboxd est mis en avant, « Télécharger » reste possible (le .mkv prendra le nom tiré du fichier).

### Pendant l'analyse

- Ouvrir le .torrent l'ajoute au moteur avec seulement les petits fichiers de métadonnées voulus (aucun si le torrent n'en a). Upload plafonné dès l'ajout.
- « Annuler » ou fermer la fenêtre : le torrent est retiré du moteur avec ses fichiers.
- L'analyse télécharge dans le dossier de téléchargement par défaut. Si le dossier choisi est sur un autre disque, « Télécharger » retire le torrent d'analyse et l'ajoute à nouveau avec le dossier de téléchargement de ce disque (règle existante), avant de rendre les vidéos voulues.
- « Télécharger » : toutes les vidéos deviennent voulues (les fichiers techniques — `padding_file`, `sample`, images, `.sqlite`… — restent non voulus), le film entre dans la file comme un film YTS, dans le dossier choisi.

### Film ou plusieurs vidéos

- Vidéos retenues : fichiers vidéo du torrent sans « sample » dans le nom et d'au moins 10 % de la taille du plus gros.
- Une seule vidéo retenue : film seul, traitement actuel.
- Plusieurs : un dossier `(Année) Titre` dans le dossier choisi ; pour chaque vidéo, dans l'ordre des noms, un .mkv nommé d'après le fichier source (nom sans extension, nettoyé des tags de release), suffixé « (2) » en cas de collision. Exemple pour Fanny et Alexandre : `(1982) Fanny och Alexander/Fanny and Alexander (Complete TV Version) - Episode 1.mkv`.
- Sous-titres par vidéo : recherche par empreinte du fichier (moviehash) d'abord ; pour un film seul, puis par IMDb comme aujourd'hui ; pour un épisode, rien d'autre (une recherche par IMDb du film donnerait des sous-titres du film entier, mal synchronisés). Sans résultat : .mkv sans sous-titres.
- Quota OpenSubtitles pendant une série : les .mkv déjà faits restent, les suivants attendent la reprise ; une vidéo déjà convertie n'est pas refaite.

## Laissé au constructeur

- Le découpage (proposé : `internal/torrentfile` pour lire un .torrent et choisir les fichiers, `internal/identify` pour la reconnaissance, extension de `jobs.Job` pour plusieurs vidéos).
- L'interface d'engine pour les fichiers voulus (proposé : `SetWanted(hash string, files []int) error` dans `engine.Engine`, implémenté par l'intégré via les priorités de fichiers d'anacrolix et par Transmission via `files-wanted`/`files-unwanted`).
- Le nettoyage exact des noms de fichiers d'épisode.
- Le rendu de la fenêtre d'ajout en mode torrent, dans le style de l'existante.

## Appels faits par Claude (à vérifier)

- todown s'ajoute à « Ouvrir avec » sans devenir l'app par défaut des .torrent.
- 30 s au plus pour lire les métadonnées internes ; ensuite on garde la meilleure supposition.
- Épisodes : sous-titres par empreinte seulement (pas par IMDb du film).
- Vidéos retenues : ≥ 10 % de la plus grosse, sans « sample ».
- Noms des .mkv d'épisodes : ceux des fichiers source, nettoyés.
- Magnets depuis le navigateur : hors de cette version.
