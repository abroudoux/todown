# Chercher sur Internet Archive les films absents de YTS — conception

## Pourquoi

Les films anciens, rares ou du domaine public manquent souvent sur YTS. Aujourd'hui, un tel film ajouté par lien Letterboxd donne une erreur dans la fenêtre d'ajout, et dans un import de liste il finit dans « Non téléchargés » (« pas sur YTS »). Beaucoup de ces films sont sur Internet Archive (archive.org), avec un torrent. Le but : que todown les y trouve et les télécharge par le flux habituel (.mkv renommé, sous-titres FR/EN synchronisés), sans que l'utilisateur ait à chercher lui-même.

## Objectifs

- Quand YTS n'a rien pour un film, todown cherche sur archive.org.
- Ce qui est trouvé apparaît comme une version du film, dans la fenêtre d'ajout habituelle (« Internet Archive · 720p · 1,4 Go »).
- Automatique quand la correspondance est sûre ; proposé sinon (règles plus bas).
- Le même code sert à l'ajout d'un film seul et à l'import d'une liste.
- Résultat identique à un film YTS : `(Année) Titre - 1h29.mkv` avec sous-titres ; un élément à plusieurs vidéos (épisodes, parties) donne un dossier `(Année) Titre` avec un .mkv par vidéo, comme un .torrent ouvert.

## Non-objectifs

- Chercher sur archive.org quand YTS a déjà le film (YTS reste la source principale).
- Télécharger depuis archive.org en HTTP direct : le moteur torrent (intégré ou Transmission) reste le seul moteur ; les torrents archive.org ont des sources web que le moteur utilise.
- Les séries TV au sens saisons/épisodes.
- D'autres sites que archive.org.

## Anti-objectifs

- Un mauvais film téléchargé sans que l'utilisateur l'ait vu.
- Une copie en dessous de 480p, proposée ou téléchargée.
- Plusieurs .mkv du même film parce que l'élément contient l'original et ses copies dérivées.
- Une fenêtre d'ajout qui attend archive.org alors que YTS a déjà répondu avec des versions.

## Constat sur archive.org (essais du 4 décembre 2026)

- La recherche (`https://archive.org/advancedsearch.php`, sans clé) accepte `title:(…) AND year:… AND mediatype:movies` et renvoie identifiant, titre, année, nombre de téléchargements. Pour Nosferatu 1922 : 42 résultats.
- L'identifiant IMDb n'est presque jamais dans les métadonnées (`external-identifier`, `imdb` vides sur tous les éléments essayés) ; la recherche par IMDb ne renvoie rien. Il apparaît parfois dans la description libre.
- `https://archive.org/metadata/<identifiant>` décrit chaque fichier : `source` (`original` ou `derivative`), `format`, `height`, `width`, `length` (secondes), `size`. On choisit donc les fichiers sans rien télécharger.
- Le torrent d'un élément est `https://archive.org/download/<identifiant>/<identifiant>_archive.torrent` ; il contient tous les fichiers de l'élément (originaux, dérivés, images, métadonnées).
- Exemples : Fanny et Alexandre = 4 originaux MPEG4 720p (épisodes) ; Nosferatu (deux éléments) = un original en 360p plus des dérivés.

## Approches considérées

1. **Archive.org devient une source de versions dans la fenêtre d'ajout — retenue (choix d'Arthur).** La recherche s'ajoute au moment où todown cherche les versions YTS ; les éléments trouvés s'affichent comme des versions ; le téléchargement réutilise ce que fait l'ouverture d'un .torrent (torrent hors YTS, seuls certains fichiers voulus, une ou plusieurs vidéos). Même code pour un film seul et une liste, pas de nouvelle fenêtre.
2. **Un élément trouvé passe par la fenêtre d'ouverture d'un .torrent.** Presque tout existe, mais cette fenêtre attend un clic (mal adapté aux listes et à l'automatique) et refait une reconnaissance du film déjà connu par Letterboxd. Écartée.
3. **Téléchargement HTTP direct depuis archive.org.** Un second moteur à maintenir. Écartée.

## Ce qui est décidé

### Quand chercher

- Seulement quand YTS ne renvoie aucun film ou aucune version pour le film Letterboxd. Si YTS a des versions, archive.org n'est pas interrogé.

### Recherche et choix de l'élément

1. Recherche par titre (le titre Letterboxd) et année exacte, `mediatype:movies`.
2. Pour chaque résultat (les plus téléchargés d'abord, nombre limité), lecture des métadonnées de l'élément.
3. Vidéos retenues dans un élément : les fichiers vidéo `original` ; un original n'est gardé que s'il fait au moins 480 pixels de haut. Les dérivés ne servent que si l'élément n'a aucun original vidéo (on prend alors le dérivé de plus grande hauteur). Des originaux de même durée (à 1 % près) sont le même film en plusieurs fichiers (.mkv et .mp4, deux résolutions) : seul le plus haut est gardé. Après ça, un seul fichier retenu = un film ; plusieurs = plusieurs vidéos (épisodes, parties).
4. Un élément sans vidéo d'au moins 480p est ignoré : ni proposé ni téléchargé.
5. Entre plusieurs éléments valables, le meilleur : la plus grande hauteur, puis le plus téléchargé.

### Automatique ou proposé (choix d'Arthur : option B, jamais en dessous de 480p)

Automatique quand les trois correspondent :

- le titre de l'élément, nettoyé (année, durée, étoiles, ponctuation retirées), est le titre Letterboxd (ou son titre original) ;
- l'année de l'élément est celle de Letterboxd ;
- la durée totale des vidéos retenues est celle de Letterboxd à quelques minutes près.

Sinon, l'élément est proposé.

- **Film seul** : jusqu'à 3 éléments archive.org apparaissent dans la liste des versions, le meilleur en premier. Un élément automatique est sélectionné par défaut. Un élément proposé n'est jamais sélectionné d'avance : l'utilisateur le choisit lui-même avant « Télécharger ». Chaque élément proposé porte la mention « Trouvé par le titre sur Internet Archive : vérifie que c'est le bon film » et un lien vers sa page archive.org.
- **Liste** : automatique → le film est lancé comme les autres, dans le dossier de la liste. Proposé → il va dans « Non téléchargés » avec la raison « Trouvé sur Internet Archive, à vérifier » et un bouton qui ouvre la fenêtre d'ajout du film. Lancé depuis là, le film va dans le dossier de la liste (pas le dossier des films), et sa ligne quitte « Non téléchargés ». L'entrée de « Non téléchargés » garde pour cela le dossier de la liste.
- **Ligne de commande** (`todown add`) : même recherche. Automatique → téléchargé comme une version YTS (`--quality` ne s'applique qu'à YTS). Proposé → rien n'est téléchargé : la commande l'explique et donne le lien de l'élément archive.org, à ouvrir dans l'app.

### Durée Letterboxd

- La page Letterboxd du film donne sa durée en minutes ; `letterboxd.Film` la lit (nouveau champ). Sans durée connue, la correspondance n'est pas sûre : proposé.

### Téléchargement

- Le .torrent de l'élément est téléchargé, gardé comme un .torrent ouvert, ajouté au moteur avec seulement les vidéos retenues voulues (`SetWanted`), upload plafonné, pas de seed, 10 Go gardés libres, téléchargement sur le disque de destination.
- Le job porte titre, année, IMDb de Letterboxd, et la liste des vidéos s'il y en a plusieurs : la fin (remux, sous-titres, renommage) est celle d'un .torrent ouvert.
- Sous-titres : comme aujourd'hui (film seul : empreinte puis IMDb ; épisodes : empreinte seulement). Règle inchangée : pas de sous-titres trouvés → .mkv quand même ; quota/refus OpenSubtitles → attente.

## Laissé au constructeur

- Le découpage (proposé : un paquet `internal/archive` pour la recherche et le choix des fichiers ; la version archive.org portée par les types existants des versions avec une source).
- La clé d'une version archive.org avant de connaître son empreinte (l'identifiant de l'élément convient), et un cache pour que « Télécharger » ne refasse pas une recherche qui choisirait autre chose.
- Le nombre de résultats lus et le délai maximal de la recherche (la fenêtre d'ajout ne doit pas attendre longtemps).
- La tolérance exacte de la durée et le nettoyage des titres.
- Le rendu de la version archive.org dans la fenêtre d'ajout et du bouton dans « Non téléchargés », dans le style existant.

## Appels faits par Claude (à vérifier)

- archive.org n'est interrogé que si YTS n'a rien.
- Les originaux d'abord ; un dérivé seulement sans original vidéo.
- « Jamais en dessous de 480p » compris comme : ni proposé, ni téléchargé.
- Le meilleur élément : plus grande hauteur, puis plus téléchargé.
- Sans durée Letterboxd : proposé, jamais automatique.
- Originaux de même durée à 1 % près = doublons du même film, le plus haut gardé.
- Fenêtre d'ajout : jusqu'à 3 éléments ; un élément proposé n'est jamais sélectionné d'avance.
- Liste : un film proposé, lancé depuis « Non téléchargés », va dans le dossier de la liste et quitte « Non téléchargés ».
- Ligne de commande : automatique téléchargé, proposé seulement indiqué avec son lien.
