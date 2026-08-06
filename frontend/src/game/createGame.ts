import Phaser from "phaser";
import { telemetry } from "../lib/telemetry";

interface GameCallbacks {
  onScoreChange: (score: number) => void;
}

const WIDTH = 540;
const HEIGHT = 960;

export function createGame(parent: HTMLElement, callbacks: GameCallbacks): Phaser.Game {
  class CloudRunnerScene extends Phaser.Scene {
    private player!: Phaser.Physics.Arcade.Sprite;
    private cursors!: Phaser.Types.Input.Keyboard.CursorKeys;
    private controls!: Record<"W" | "A" | "S" | "D" | "SPACE" | "SHIFT", Phaser.Input.Keyboard.Key>;
    private bullets!: Phaser.Physics.Arcade.Group;
    private enemies!: Phaser.Physics.Arcade.Group;
    private shards!: Phaser.Physics.Arcade.Group;
    private obstacles!: Phaser.Physics.Arcade.Group;
    private background!: Phaser.GameObjects.TileSprite;
    private starLayer!: Phaser.GameObjects.TileSprite;
    private mistLayer!: Phaser.GameObjects.TileSprite;
    private scoreText!: Phaser.GameObjects.Text;
    private healthText!: Phaser.GameObjects.Text;
    private comboText!: Phaser.GameObjects.Text;
    private dashText!: Phaser.GameObjects.Text;
    private score = 0;
    private health = 100;
    private combo = 0;
    private comboExpiresAt = 0;
    private nextShotAt = 0;
    private shotSequence = 0;
    private nextDashAt = 0;
    private dashEndsAt = 0;
    private invulnerableUntil = 0;
    private startedAt = 0;
    private gameOver = false;
    private lastDirection = new Phaser.Math.Vector2(0, -1);
    private lastTapAt = 0;

    preload(): void {
      const loadingBar = this.add.graphics().setDepth(100);
      const loadingLabel = this.add.text(WIDTH / 2, HEIGHT / 2 - 32, "正在开启星辉之门…", this.hudStyle(17, "#d9469a")).setOrigin(0.5).setDepth(100);
      this.load.on("progress", (progress: number) => {
        loadingBar.clear().fillStyle(0xfff1f7, 0.94).fillRoundedRect(70, HEIGHT / 2, WIDTH - 140, 12, 6);
        loadingBar.fillGradientStyle(0xf472b6, 0xc084fc, 0xf472b6, 0xc084fc, 1).fillRoundedRect(70, HEIGHT / 2, (WIDTH - 140) * progress, 12, 6);
        loadingLabel.setText(`正在开启星辉之门… ${Math.round(progress * 100)}%`);
      });
      this.load.on("loaderror", (file: Phaser.Loader.File) => loadingLabel.setText(`素材加载失败：${file.key}`).setColor("#fb7185"));
      this.load.once("complete", () => {
        loadingBar.destroy();
        loadingLabel.destroy();
      });
      for (const name of ["dream-sky-city-v2", "starlight-player-v2", "thorn-butterfly-v2", "moon-rabbit-elite-v2", "rose-heart-crystal-v2", "moon-macaron-mine-v2"]) {
        this.load.image(name, `/assets/game/${name}.png`);
      }
    }

    create(): void {
      this.createTextures();
      const backgroundImage = this.textures.get("dream-sky-city-v2").getSourceImage() as HTMLImageElement;
      if (!this.textures.exists("dream-sky-loop")) {
        const loopCanvas = document.createElement("canvas");
        loopCanvas.width = backgroundImage.width;
        loopCanvas.height = backgroundImage.height * 2;
        const context = loopCanvas.getContext("2d");
        if (context) {
          context.drawImage(backgroundImage, 0, 0);
          context.save();
          context.translate(0, loopCanvas.height);
          context.scale(1, -1);
          context.drawImage(backgroundImage, 0, 0);
          context.restore();
          this.textures.addCanvas("dream-sky-loop", loopCanvas);
        }
      }
      const backgroundScale = WIDTH / backgroundImage.width;
      this.background = this.add.tileSprite(WIDTH / 2, HEIGHT / 2, WIDTH, HEIGHT, "dream-sky-loop").setTileScale(backgroundScale).setAlpha(0.98);
      this.starLayer = this.add.tileSprite(WIDTH / 2, HEIGHT / 2, WIDTH, HEIGHT, "stars").setBlendMode(Phaser.BlendModes.ADD).setAlpha(0.72);
      this.mistLayer = this.add.tileSprite(WIDTH / 2, HEIGHT / 2, WIDTH, HEIGHT, "mist").setBlendMode(Phaser.BlendModes.SCREEN).setAlpha(0.2).setDepth(9);
      this.add.rectangle(WIDTH / 2, HEIGHT / 2, WIDTH, HEIGHT, 0x7c3f85, 0.035);

      this.bullets = this.physics.add.group({ maxSize: 70 });
      this.enemies = this.physics.add.group();
      this.shards = this.physics.add.group();
      this.obstacles = this.physics.add.group();
      this.player = this.physics.add.sprite(WIDTH / 2, HEIGHT * 0.78, "starlight-player-v2").setDepth(6).setScale(0.19);
      this.player.setCircle(120, 136, 136).setCollideWorldBounds(true).setDrag(900, 900).setMaxVelocity(320);

      this.cursors = this.input.keyboard!.createCursorKeys();
      this.controls = this.input.keyboard!.addKeys({
        W: Phaser.Input.Keyboard.KeyCodes.W,
        A: Phaser.Input.Keyboard.KeyCodes.A,
        S: Phaser.Input.Keyboard.KeyCodes.S,
        D: Phaser.Input.Keyboard.KeyCodes.D,
        SPACE: Phaser.Input.Keyboard.KeyCodes.SPACE,
        SHIFT: Phaser.Input.Keyboard.KeyCodes.SHIFT,
      }) as typeof this.controls;

      this.physics.add.overlap(this.bullets, this.enemies, this.hitEnemy, undefined, this);
      this.physics.add.overlap(this.player, this.enemies, this.hitPlayer, undefined, this);
      this.physics.add.overlap(this.player, this.shards, this.collectShard, undefined, this);
      this.physics.add.overlap(this.bullets, this.obstacles, this.hitObstacle, undefined, this);
      this.physics.add.overlap(this.player, this.obstacles, this.hitObstaclePlayer, undefined, this);

      this.scoreText = this.add.text(18, 18, "星光 000000", this.hudStyle(17, "#fff8fc")).setDepth(20);
      this.healthText = this.add.text(18, 46, "心愿值 100", this.hudStyle(14, "#f9a8d4")).setDepth(20);
      this.comboText = this.add.text(WIDTH / 2, 18, "", this.hudStyle(17, "#fde68a")).setOrigin(0.5, 0).setDepth(20);
      this.dashText = this.add.text(WIDTH - 18, 18, "闪耀就绪", this.hudStyle(13, "#ddd6fe")).setOrigin(1, 0).setDepth(20);
      this.add.text(WIDTH - 18, HEIGHT - 15, "拖动移动 · 双击 / SHIFT 闪耀冲刺 · 自动施法", this.hudStyle(11, "#fff1f7")).setOrigin(1, 1).setDepth(20);

      for (let index = 0; index < 4; index += 1) this.spawnShard(Phaser.Math.Between(170, 720), Phaser.Math.Between(60, 420));
      this.time.addEvent({ delay: 720, loop: true, callback: this.spawnEnemy, callbackScope: this });
      this.time.addEvent({ delay: 1_450, loop: true, callback: this.spawnObstacle, callbackScope: this });
      this.input.on("pointerdown", () => {
        const now = this.time.now;
        if (now - this.lastTapAt < 280) this.tryDash(now);
        this.lastTapAt = now;
      });
      this.createSpeedLines();
      this.startedAt = this.time.now;
      callbacks.onScoreChange(0);
      telemetry.track("game_started", { renderer: this.game.renderer.type, mode: "survival" });
    }

    update(time: number): void {
      if (this.gameOver) return;
      this.background.tilePositionY -= 0.48;
      this.starLayer.tilePositionY -= 1.15;
      this.mistLayer.tilePositionY -= 2.55;
      this.updatePlayer(time);
      this.updateEnemies(time);
      this.updateCombat(time);
      this.updateHud(time);
      if (this.combo > 0 && time > this.comboExpiresAt) {
        this.combo = 0;
        this.comboText.setText("");
      }
    }

    private updatePlayer(time: number): void {
      const direction = new Phaser.Math.Vector2(
        Number(this.cursors.right.isDown || this.controls.D.isDown) - Number(this.cursors.left.isDown || this.controls.A.isDown),
        Number(this.cursors.down.isDown || this.controls.S.isDown) - Number(this.cursors.up.isDown || this.controls.W.isDown),
      );
      const pointer = this.input.activePointer;
      if (pointer.isDown && pointer.y > HEIGHT * 0.24) {
        const distance = Phaser.Math.Distance.Between(this.player.x, this.player.y, pointer.x, pointer.y);
        if (distance > 18) direction.set(pointer.x - this.player.x, pointer.y - this.player.y);
      }
      if (direction.lengthSq() > 0) {
        direction.normalize();
        this.lastDirection.copy(direction);
      }

      if (Phaser.Input.Keyboard.JustDown(this.controls.SHIFT)) this.tryDash(time);

      const body = this.player.body as Phaser.Physics.Arcade.Body;
      if (time < this.dashEndsAt) {
        body.setVelocity(this.lastDirection.x * 650, this.lastDirection.y * 650);
        if (Math.floor(time / 35) % 2 === 0) this.burst(this.player.x, this.player.y, 0xf9a8d4, 3, 55);
      } else {
        body.setVelocity(direction.x * 235, direction.y * 235);
      }

      const target = this.nearestEnemy();
      const aimAngle = target ? Phaser.Math.Angle.Between(this.player.x, this.player.y, target.x, target.y) : -Math.PI / 2;
      this.player.setRotation(aimAngle + Math.PI / 2);
    }

    private updateCombat(time: number): void {
      if (time < this.nextShotAt) return;
      this.nextShotAt = time + 145;
      const nearest = this.nearestEnemy();
      const angle = nearest ? Phaser.Math.Angle.Between(this.player.x, this.player.y, nearest.x, nearest.y) : -Math.PI / 2;
      const bullet = this.bullets.get(this.player.x, this.player.y, "bolt") as Phaser.Physics.Arcade.Sprite | null;
      if (!bullet) return;
      bullet.enableBody(true, this.player.x, this.player.y, true, true).setDepth(3).setRotation(angle);
      bullet.setData("damage", 1);
      const shotID = ++this.shotSequence;
      bullet.setData("shotID", shotID);
      bullet.body!.velocity.set(Math.cos(angle) * 560, Math.sin(angle) * 560);
      this.time.delayedCall(1_050, () => bullet.active && bullet.getData("shotID") === shotID && bullet.disableBody(true, true));
      this.burst(this.player.x + Math.cos(angle) * 24, this.player.y + Math.sin(angle) * 24, 0xf9a8d4, 4, 80);
    }

    private tryDash(time: number): void {
      if (time < this.nextDashAt || this.lastDirection.lengthSq() === 0) return;
      this.dashEndsAt = time + 180;
      this.nextDashAt = time + 1_250;
      this.invulnerableUntil = Math.max(this.invulnerableUntil, this.dashEndsAt);
      this.cameras.main.shake(110, 0.009);
      this.shockwave(this.player.x, this.player.y, 0xf0abfc, 1.9);
      this.burst(this.player.x, this.player.y, 0xf472b6, 34, 350);
      this.burst(this.player.x, this.player.y, 0xfde68a, 16, 250);
      telemetry.track("player_dashed");
    }

    private updateEnemies(time: number): void {
      const elapsedSeconds = (time - this.startedAt) / 1_000;
      for (const child of this.enemies.getChildren()) {
        const enemy = child as Phaser.Physics.Arcade.Sprite;
        const angle = Phaser.Math.Angle.Between(enemy.x, enemy.y, this.player.x, this.player.y);
        const speed = Math.min(Number(enemy.getData("speed")) + elapsedSeconds * 1.25, 255);
        enemy.body!.velocity.set(Math.cos(angle) * speed, Math.sin(angle) * speed);
        enemy.setRotation(angle + Math.PI / 2);
      }
    }

    private spawnEnemy(): void {
      if (this.gameOver || this.enemies.countActive(true) > 26) return;
      const sideEntry = Phaser.Math.Between(0, 100) < 22;
      const x = sideEntry ? (Phaser.Math.Between(0, 1) ? -45 : WIDTH + 45) : Phaser.Math.Between(55, WIDTH - 55);
      const y = sideEntry ? Phaser.Math.Between(70, HEIGHT * 0.48) : -55;
      const roll = Phaser.Math.Between(0, 100);
      const kind = roll < 14 ? "moon-rabbit" : roll < 58 ? "thorn-butterfly" : "swift-butterfly";
      const texture = kind === "moon-rabbit" ? "moon-rabbit-elite-v2" : "thorn-butterfly-v2";
      const hp = kind === "moon-rabbit" ? 8 : kind === "thorn-butterfly" ? 3 : 2;
      const speed = kind === "moon-rabbit" ? 62 : kind === "thorn-butterfly" ? 125 : 165;
      const scale = kind === "moon-rabbit" ? 0.2 : kind === "thorn-butterfly" ? 0.145 : 0.125;
      const enemy = this.enemies.create(x, y, texture) as Phaser.Physics.Arcade.Sprite;
      enemy.setDepth(4).setScale(scale).setCircle(145, 110, 108);
      enemy.setDataEnabled().setData("hp", hp).setData("fast", kind === "swift-butterfly").setData("speed", speed).setData("kind", kind);
      if (kind === "swift-butterfly") enemy.setTint(0xc4b5fd);
      enemy.setScale(scale * 0.2).setAlpha(0);
      this.tweens.add({ targets: enemy, scale, alpha: 1, duration: 220, ease: "Back.Out" });
    }

    private hitEnemy: Phaser.Types.Physics.Arcade.ArcadePhysicsCallback = (bulletObject, enemyObject): void => {
      const bullet = bulletObject as Phaser.Physics.Arcade.Sprite;
      const enemy = enemyObject as Phaser.Physics.Arcade.Sprite;
      bullet.disableBody(true, true);
      const hp = Number(enemy.getData("hp")) - 1;
      enemy.setData("hp", hp).setTintFill(0xffffff);
      this.time.delayedCall(55, () => enemy.active && enemy.clearTint());
      this.burst(enemy.x, enemy.y, 0xf9a8d4, 7, 125);
      if (hp > 0) return;

      const x = enemy.x;
      const y = enemy.y;
      enemy.destroy();
      this.combo = Math.min(this.combo + 1, 12);
      this.comboExpiresAt = this.time.now + 2_100;
      const eliteBonus = enemy.getData("kind") === "moon-rabbit" ? 110 : 25;
      this.addScore(eliteBonus * Math.max(1, this.combo));
      this.comboText.setText(`星辉连击 ×${this.combo}`).setScale(1.45);
      this.tweens.add({ targets: this.comboText, scale: 1, duration: 160, ease: "Back.Out" });
      this.cameras.main.shake(120, 0.006 + this.combo * 0.00045);
      this.shockwave(x, y, enemy.getData("kind") === "moon-rabbit" ? 0xfde68a : 0xf472b6, enemy.getData("kind") === "moon-rabbit" ? 2.8 : 1.6);
      this.burst(x, y, 0xf472b6, enemy.getData("kind") === "moon-rabbit" ? 60 : 36, 410);
      this.burst(x, y, 0xfde68a, 22, 285);
      this.burst(x, y, 0xc4b5fd, 18, 245);
      if (Phaser.Math.Between(0, 100) < 46) this.spawnShard(x, y);
      telemetry.track("enemy_destroyed", { combo: this.combo, score: this.score });
    };

    private hitPlayer: Phaser.Types.Physics.Arcade.ArcadePhysicsCallback = (_playerObject, enemyObject): void => {
      if (this.time.now < this.invulnerableUntil || this.gameOver) return;
      const enemy = enemyObject as Phaser.Physics.Arcade.Sprite;
      this.invulnerableUntil = this.time.now + 850;
      const damage = Number(enemy.getData("damage") ?? (enemy.getData("fast") ? 14 : 22));
      this.health = Math.max(0, this.health - damage);
      this.combo = 0;
      this.comboText.setText("");
      this.cameras.main.shake(190, 0.014);
      this.cameras.main.flash(100, 255, 40, 75, false);
      this.shockwave(this.player.x, this.player.y, 0xff315b, 2.2);
      this.burst(this.player.x, this.player.y, 0xff315b, 48, 420);
      enemy.destroy();
      this.player.setTintFill(0xffffff);
      this.tweens.add({ targets: this.player, alpha: 0.2, yoyo: true, repeat: 5, duration: 65, onComplete: () => this.player.clearTint().setAlpha(1) });
      telemetry.track("player_hit", { health: this.health });
      if (this.health <= 0) this.endGame();
    };

    private collectShard: Phaser.Types.Physics.Arcade.ArcadePhysicsCallback = (_playerObject, shardObject): void => {
      const shard = shardObject as Phaser.Physics.Arcade.Sprite;
      const x = shard.x;
      const y = shard.y;
      shard.destroy();
      this.addScore(40 + this.combo * 10);
      this.health = Math.min(100, this.health + 5);
      this.burst(x, y, 0xfbbf24, 15, 190);
      telemetry.track("data_shard_collected", { score: this.score });
    };

    private spawnShard(x: number, y: number): void {
      const shard = this.shards.create(x, y, "shard") as Phaser.Physics.Arcade.Sprite;
      shard.setDepth(2).setCircle(10, 6, 6).setData("bornAt", this.time.now);
      this.tweens.add({ targets: shard, angle: 360, scale: { from: 0.75, to: 1.08 }, yoyo: true, repeat: -1, duration: 850 });
      this.time.delayedCall(8_000, () => shard.active && shard.destroy());
    }

    private spawnObstacle(): void {
      if (this.gameOver || this.obstacles.countActive(true) > 9) return;
      const kinds = ["heart-barrier", "moon-mine", "star-gate", "crystal-cluster"];
      const kind = Phaser.Utils.Array.GetRandom(kinds);
      const texture = kind === "moon-mine" || kind === "star-gate" ? "moon-macaron-mine-v2" : "rose-heart-crystal-v2";
      const obstacle = this.obstacles.create(Phaser.Math.Between(55, WIDTH - 55), -90, texture) as Phaser.Physics.Arcade.Sprite;
      const scale = kind === "star-gate" ? 0.2 : kind === "crystal-cluster" ? 0.18 : 0.15;
      const hp = kind === "star-gate" ? 99 : kind === "crystal-cluster" ? 6 : kind === "heart-barrier" ? 4 : 2;
      const damage = kind === "star-gate" ? 34 : kind === "moon-mine" ? 28 : 20;
      obstacle.setDepth(5).setScale(scale).setCircle(155, 101, 101).setAngularVelocity(Phaser.Math.Between(-55, 55));
      obstacle.setDataEnabled().setData("hp", hp).setData("kind", kind).setData("damage", damage);
      obstacle.body!.velocity.set(Phaser.Math.Between(-22, 22), Phaser.Math.Between(105, 185));
      if (kind === "moon-mine") this.tweens.add({ targets: obstacle, scale: scale * 1.14, alpha: 0.76, yoyo: true, repeat: -1, duration: 420 });
      this.time.delayedCall(8_500, () => obstacle.active && obstacle.destroy());
    }

    private hitObstacle: Phaser.Types.Physics.Arcade.ArcadePhysicsCallback = (bulletObject, obstacleObject): void => {
      const bullet = bulletObject as Phaser.Physics.Arcade.Sprite;
      const obstacle = obstacleObject as Phaser.Physics.Arcade.Sprite;
      bullet.disableBody(true, true);
      const hp = Number(obstacle.getData("hp")) - 1;
      obstacle.setData("hp", hp).setTintFill(0xffffff);
      this.time.delayedCall(45, () => obstacle.active && obstacle.clearTint());
      this.burst(bullet.x, bullet.y, obstacle.getData("kind") === "star-gate" ? 0xc4b5fd : 0xf9a8d4, 9, 165);
      if (hp > 0) return;
      const x = obstacle.x;
      const y = obstacle.y;
      const kind = String(obstacle.getData("kind"));
      obstacle.destroy();
      this.addScore(kind === "crystal-cluster" ? 150 : 75);
      this.shockwave(x, y, kind === "moon-mine" ? 0xf472b6 : 0xc4b5fd, 2.4);
      this.burst(x, y, 0xf472b6, 50, 460);
      this.burst(x, y, 0xfde68a, 26, 320);
      this.cameras.main.shake(150, 0.011);
    };

    private hitObstaclePlayer: Phaser.Types.Physics.Arcade.ArcadePhysicsCallback = (playerObject, obstacleObject): void => {
      this.hitPlayer(playerObject, obstacleObject);
    };

    private nearestEnemy(): Phaser.Physics.Arcade.Sprite | null {
      let nearest: Phaser.Physics.Arcade.Sprite | null = null;
      let nearestDistance = Number.POSITIVE_INFINITY;
      for (const child of this.enemies.getChildren()) {
        const enemy = child as Phaser.Physics.Arcade.Sprite;
        const distance = Phaser.Math.Distance.Squared(this.player.x, this.player.y, enemy.x, enemy.y);
        if (distance < nearestDistance) {
          nearest = enemy;
          nearestDistance = distance;
        }
      }
      return nearest;
    }

    private addScore(points: number): void {
      this.score += points;
      callbacks.onScoreChange(this.score);
      this.scoreText.setText(`星光 ${String(this.score).padStart(6, "0")}`);
    }

    private updateHud(time: number): void {
      const healthColor = this.health > 55 ? "#f9a8d4" : this.health > 25 ? "#fde68a" : "#fb7185";
      this.healthText.setText(`心愿值 ${String(this.health).padStart(3, "0")}`).setColor(healthColor);
      const remaining = Math.max(0, this.nextDashAt - time);
      this.dashText.setText(remaining === 0 ? "闪耀就绪" : `闪耀 ${(remaining / 1_000).toFixed(1)}s`);
    }

    private endGame(): void {
      this.gameOver = true;
      this.physics.pause();
      this.player.setTint(0xc4b5fd);
      this.add.rectangle(WIDTH / 2, HEIGHT / 2, WIDTH, HEIGHT, 0x5b3267, 0.58).setDepth(30);
      this.add.text(WIDTH / 2, HEIGHT / 2 - 58, "☾  星光暂歇  ✦", this.hudStyle(30, "#fbcfe8")).setOrigin(0.5).setDepth(31);
      this.add.text(WIDTH / 2, HEIGHT / 2 + 2, `本次收集  ${this.score}  星光`, this.hudStyle(18, "#fff7ed")).setOrigin(0.5).setDepth(31);
      this.add.text(WIDTH / 2, HEIGHT / 2 + 50, "点击屏幕或按 ENTER 再次启航", this.hudStyle(14, "#ddd6fe")).setOrigin(0.5).setDepth(31);
      this.input.keyboard!.once("keydown-ENTER", () => this.scene.restart());
      this.input.once("pointerdown", () => this.scene.restart());
      telemetry.track("game_over", { score: this.score, survivedSeconds: Math.round((this.time.now - this.startedAt) / 1_000) });
    }

    private burst(x: number, y: number, tint: number, quantity: number, speed: number): void {
      const emitter = this.add.particles(x, y, "particle", {
        speed: { min: speed * 0.2, max: speed },
        angle: { min: 0, max: 360 },
        lifespan: { min: 220, max: 760 },
        scale: { start: 1.8, end: 0 },
        tint,
        blendMode: Phaser.BlendModes.ADD,
        emitting: false,
      }).setDepth(8);
      emitter.explode(quantity);
      this.time.delayedCall(600, () => emitter.destroy());
    }

    private shockwave(x: number, y: number, tint: number, targetScale: number): void {
      const ring = this.add.image(x, y, "ring").setTint(tint).setBlendMode(Phaser.BlendModes.ADD).setScale(0.12).setAlpha(0.95).setDepth(8);
      this.tweens.add({ targets: ring, scale: targetScale, alpha: 0, duration: 360, ease: "Quad.Out", onComplete: () => ring.destroy() });
    }

    private createSpeedLines(): void {
      this.add.particles(0, 0, "streak", {
        x: { min: 20, max: WIDTH - 20 },
        y: -30,
        speed: { min: 620, max: 1_050 },
        angle: 90,
        lifespan: { min: 720, max: 1_250 },
        frequency: 42,
        quantity: 1,
        alpha: { start: 0.78, end: 0 },
        scale: { start: 1, end: 0.15 },
        tint: [0xf9a8d4, 0xc4b5fd, 0xfde68a, 0xffffff],
        blendMode: Phaser.BlendModes.ADD,
      }).setDepth(10);
    }

    private createTextures(): void {
      if (this.textures.exists("bolt")) return;
      const graphics = this.make.graphics({ x: 0, y: 0 }, false);

      graphics.fillStyle(0xfde68a, 1).lineStyle(2, 0xffffff, 1);
      graphics.beginPath().moveTo(16, 1).lineTo(20, 11).lineTo(31, 12).lineTo(22, 19).lineTo(25, 30).lineTo(16, 24).lineTo(7, 30).lineTo(10, 19).lineTo(1, 12).lineTo(12, 11).closePath().fillPath().strokePath();
      graphics.fillStyle(0xf9a8d4, 0.9).fillCircle(16, 16, 4);
      graphics.generateTexture("shard", 32, 32).clear();

      graphics.fillStyle(0xf472b6, 1).fillRoundedRect(0, 0, 20, 6, 3);
      graphics.fillStyle(0xffffff, 0.95).fillRoundedRect(4, 1, 13, 4, 2);
      graphics.generateTexture("bolt", 20, 6).clear();
      graphics.fillStyle(0xffffff, 1).fillCircle(4, 4, 4);
      graphics.generateTexture("particle", 8, 8).clear();

      graphics.lineStyle(4, 0xffffff, 1).strokeCircle(32, 32, 27);
      graphics.generateTexture("ring", 64, 64).clear();
      graphics.fillStyle(0xffffff, 1).fillRoundedRect(1, 0, 3, 42, 2);
      graphics.generateTexture("streak", 5, 42).clear();

      for (let index = 0; index < 95; index += 1) {
        const size = Phaser.Math.Between(1, 3);
        const colors = [0xffffff, 0xf9a8d4, 0xc4b5fd, 0xfde68a];
        graphics.fillStyle(colors[index % colors.length], Phaser.Math.FloatBetween(0.25, 0.92));
        graphics.fillCircle(Phaser.Math.Between(0, 255), Phaser.Math.Between(0, 255), size);
      }
      graphics.generateTexture("stars", 256, 256).clear();

      for (let index = 0; index < 24; index += 1) {
        graphics.fillStyle(index % 3 === 0 ? 0xf9a8d4 : 0xc4b5fd, Phaser.Math.FloatBetween(0.025, 0.07));
        graphics.fillCircle(Phaser.Math.Between(-20, 275), Phaser.Math.Between(-20, 275), Phaser.Math.Between(32, 74));
      }
      graphics.generateTexture("mist", 256, 256).destroy();
    }

    private hudStyle(size: number, color = "#fff8fc"): Phaser.Types.GameObjects.Text.TextStyle {
      return { fontFamily: '"Avenir Next", "PingFang SC", sans-serif', fontStyle: "bold", fontSize: `${size}px`, color, stroke: "#6d3f75", strokeThickness: 5, shadow: { offsetX: 0, offsetY: 2, color: "#3f2149", blur: 6, fill: true } };
    }
  }

  return new Phaser.Game({
    type: Phaser.AUTO,
    parent,
    width: WIDTH,
    height: HEIGHT,
    physics: { default: "arcade", arcade: { debug: false } },
    scene: CloudRunnerScene,
    scale: { mode: Phaser.Scale.FIT, autoCenter: Phaser.Scale.CENTER_BOTH },
    render: { antialias: true, pixelArt: false },
  });
}
