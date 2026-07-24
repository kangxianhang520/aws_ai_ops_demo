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
      const loadingLabel = this.add.text(WIDTH / 2, HEIGHT / 2 - 32, "正在连接云端战场…", this.hudStyle(17, "#5eead4")).setOrigin(0.5).setDepth(100);
      this.load.on("progress", (progress: number) => {
        loadingBar.clear().fillStyle(0x0f172a, 0.92).fillRoundedRect(70, HEIGHT / 2, WIDTH - 140, 12, 6);
        loadingBar.fillStyle(0x5eead4, 1).fillRoundedRect(70, HEIGHT / 2, (WIDTH - 140) * progress, 12, 6);
        loadingLabel.setText(`正在连接云端战场… ${Math.round(progress * 100)}%`);
      });
      this.load.on("loaderror", (file: Phaser.Loader.File) => loadingLabel.setText(`素材加载失败：${file.key}`).setColor("#fb7185"));
      this.load.once("complete", () => {
        loadingBar.destroy();
        loadingLabel.destroy();
      });
      this.load.image("cloud-city-vertical", "/assets/game/cloud-city-vertical.png");
      for (const name of ["ship-cyan", "ship-violet", "enemy-red", "bomber-gold", "meteor", "plasma-mine", "firewall", "server-debris"]) {
        this.load.image(name, `/assets/game/${name}.png`);
      }
    }

    create(): void {
      this.createTextures();
      const backgroundImage = this.textures.get("cloud-city-vertical").getSourceImage() as HTMLImageElement;
      const backgroundScale = WIDTH / backgroundImage.width;
      this.background = this.add.tileSprite(WIDTH / 2, HEIGHT / 2, WIDTH, HEIGHT, "cloud-city-vertical").setTileScale(backgroundScale).setAlpha(0.88);
      this.starLayer = this.add.tileSprite(WIDTH / 2, HEIGHT / 2, WIDTH, HEIGHT, "stars").setBlendMode(Phaser.BlendModes.ADD).setAlpha(0.55);
      this.mistLayer = this.add.tileSprite(WIDTH / 2, HEIGHT / 2, WIDTH, HEIGHT, "mist").setBlendMode(Phaser.BlendModes.SCREEN).setAlpha(0.18).setDepth(9);
      this.add.rectangle(WIDTH / 2, HEIGHT / 2, WIDTH, HEIGHT, 0x020817, 0.12);

      this.bullets = this.physics.add.group({ maxSize: 70 });
      this.enemies = this.physics.add.group();
      this.shards = this.physics.add.group();
      this.obstacles = this.physics.add.group();
      this.player = this.physics.add.sprite(WIDTH / 2, HEIGHT * 0.78, "ship-cyan").setDepth(6).setScale(0.34);
      this.player.setCircle(62, 66, 66).setCollideWorldBounds(true).setDrag(900, 900).setMaxVelocity(320);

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

      this.scoreText = this.add.text(18, 18, "SCORE 000000", this.hudStyle(17)).setDepth(20);
      this.healthText = this.add.text(18, 46, "HULL 100", this.hudStyle(14, "#5eead4")).setDepth(20);
      this.comboText = this.add.text(WIDTH / 2, 18, "", this.hudStyle(17, "#fbbf24")).setOrigin(0.5, 0).setDepth(20);
      this.dashText = this.add.text(WIDTH - 18, 18, "DASH READY", this.hudStyle(13, "#a78bfa")).setOrigin(1, 0).setDepth(20);
      this.add.text(WIDTH - 18, HEIGHT - 15, "拖动移动 · 双击 / SHIFT 冲刺 · 自动开火", this.hudStyle(11, "#94a3b8")).setOrigin(1, 1).setDepth(20);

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
        if (Math.floor(time / 35) % 2 === 0) this.burst(this.player.x, this.player.y, 0x67e8f9, 2, 40);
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
      this.burst(this.player.x + Math.cos(angle) * 24, this.player.y + Math.sin(angle) * 24, 0x67e8f9, 3, 70);
    }

    private tryDash(time: number): void {
      if (time < this.nextDashAt || this.lastDirection.lengthSq() === 0) return;
      this.dashEndsAt = time + 180;
      this.nextDashAt = time + 1_250;
      this.invulnerableUntil = Math.max(this.invulnerableUntil, this.dashEndsAt);
      this.cameras.main.shake(110, 0.009);
      this.shockwave(this.player.x, this.player.y, 0xa78bfa, 1.7);
      this.burst(this.player.x, this.player.y, 0x8b5cf6, 30, 330);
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
      const kind = roll < 14 ? "bomber-gold" : roll < 58 ? "enemy-red" : "ship-violet";
      const hp = kind === "bomber-gold" ? 8 : kind === "enemy-red" ? 3 : 2;
      const speed = kind === "bomber-gold" ? 62 : kind === "enemy-red" ? 125 : 165;
      const scale = kind === "bomber-gold" ? 0.34 : kind === "enemy-red" ? 0.25 : 0.23;
      const enemy = this.enemies.create(x, y, kind) as Phaser.Physics.Arcade.Sprite;
      enemy.setDepth(4).setScale(scale).setCircle(76, 52, 55);
      enemy.setDataEnabled().setData("hp", hp).setData("fast", kind === "ship-violet").setData("speed", speed).setData("kind", kind);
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
      this.burst(enemy.x, enemy.y, 0xfb7185, 5, 110);
      if (hp > 0) return;

      const x = enemy.x;
      const y = enemy.y;
      enemy.destroy();
      this.combo = Math.min(this.combo + 1, 12);
      this.comboExpiresAt = this.time.now + 2_100;
      const eliteBonus = enemy.getData("kind") === "bomber-gold" ? 110 : 25;
      this.addScore(eliteBonus * Math.max(1, this.combo));
      this.comboText.setText(`COMBO x${this.combo}`).setScale(1.45);
      this.tweens.add({ targets: this.comboText, scale: 1, duration: 160, ease: "Back.Out" });
      this.cameras.main.shake(120, 0.006 + this.combo * 0.00045);
      this.shockwave(x, y, enemy.getData("kind") === "bomber-gold" ? 0xfbbf24 : 0xff315b, enemy.getData("kind") === "bomber-gold" ? 2.8 : 1.6);
      this.burst(x, y, 0xf43f5e, enemy.getData("kind") === "bomber-gold" ? 55 : 32, 390);
      this.burst(x, y, 0xfbbf24, 18, 260);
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
      const kinds = ["meteor", "plasma-mine", "firewall", "server-debris"];
      const kind = Phaser.Utils.Array.GetRandom(kinds);
      const obstacle = this.obstacles.create(Phaser.Math.Between(55, WIDTH - 55), -90, kind) as Phaser.Physics.Arcade.Sprite;
      const scale = kind === "firewall" ? 0.4 : kind === "server-debris" ? 0.36 : 0.3;
      const hp = kind === "firewall" ? 99 : kind === "server-debris" ? 6 : kind === "meteor" ? 4 : 2;
      const damage = kind === "firewall" ? 34 : kind === "plasma-mine" ? 28 : 20;
      obstacle.setDepth(5).setScale(scale).setCircle(82, 46, 46).setAngularVelocity(Phaser.Math.Between(-80, 80));
      obstacle.setDataEnabled().setData("hp", hp).setData("kind", kind).setData("damage", damage);
      obstacle.body!.velocity.set(Phaser.Math.Between(-22, 22), Phaser.Math.Between(105, 185));
      if (kind === "plasma-mine") this.tweens.add({ targets: obstacle, scale: scale * 1.14, alpha: 0.72, yoyo: true, repeat: -1, duration: 380 });
      this.time.delayedCall(8_500, () => obstacle.active && obstacle.destroy());
    }

    private hitObstacle: Phaser.Types.Physics.Arcade.ArcadePhysicsCallback = (bulletObject, obstacleObject): void => {
      const bullet = bulletObject as Phaser.Physics.Arcade.Sprite;
      const obstacle = obstacleObject as Phaser.Physics.Arcade.Sprite;
      bullet.disableBody(true, true);
      const hp = Number(obstacle.getData("hp")) - 1;
      obstacle.setData("hp", hp).setTintFill(0xffffff);
      this.time.delayedCall(45, () => obstacle.active && obstacle.clearTint());
      this.burst(bullet.x, bullet.y, obstacle.getData("kind") === "firewall" ? 0xa78bfa : 0xf97316, 8, 150);
      if (hp > 0) return;
      const x = obstacle.x;
      const y = obstacle.y;
      const kind = String(obstacle.getData("kind"));
      obstacle.destroy();
      this.addScore(kind === "server-debris" ? 150 : 75);
      this.shockwave(x, y, kind === "plasma-mine" ? 0xff315b : 0xf97316, 2.4);
      this.burst(x, y, 0xff6b00, 46, 440);
      this.burst(x, y, 0xfff7cc, 22, 300);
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
      this.scoreText.setText(`SCORE ${String(this.score).padStart(6, "0")}`);
    }

    private updateHud(time: number): void {
      const healthColor = this.health > 55 ? "#5eead4" : this.health > 25 ? "#fbbf24" : "#fb7185";
      this.healthText.setText(`HULL ${String(this.health).padStart(3, "0")}`).setColor(healthColor);
      const remaining = Math.max(0, this.nextDashAt - time);
      this.dashText.setText(remaining === 0 ? "DASH READY" : `DASH ${(remaining / 1_000).toFixed(1)}s`);
    }

    private endGame(): void {
      this.gameOver = true;
      this.physics.pause();
      this.player.setTint(0x64748b);
      this.add.rectangle(WIDTH / 2, HEIGHT / 2, WIDTH, HEIGHT, 0x020617, 0.72).setDepth(30);
      this.add.text(WIDTH / 2, HEIGHT / 2 - 42, "CONNECTION LOST", this.hudStyle(30, "#fb7185")).setOrigin(0.5).setDepth(31);
      this.add.text(WIDTH / 2, HEIGHT / 2 + 8, `最终得分  ${this.score}`, this.hudStyle(18, "#f8fafc")).setOrigin(0.5).setDepth(31);
      this.add.text(WIDTH / 2, HEIGHT / 2 + 50, "点击屏幕或按 ENTER 重新连接", this.hudStyle(14, "#5eead4")).setOrigin(0.5).setDepth(31);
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
        tint: [0x67e8f9, 0xa78bfa, 0xffffff],
        blendMode: Phaser.BlendModes.ADD,
      }).setDepth(10);
    }

    private createTextures(): void {
      if (this.textures.exists("bolt")) return;
      const graphics = this.make.graphics({ x: 0, y: 0 }, false);

      graphics.fillStyle(0xfbbf24, 1).lineStyle(2, 0xfef3c7, 1);
      graphics.beginPath().moveTo(16, 1).lineTo(30, 16).lineTo(16, 31).lineTo(2, 16).closePath().fillPath().strokePath();
      graphics.fillStyle(0xffffff, 0.8).fillCircle(12, 10, 3);
      graphics.generateTexture("shard", 32, 32).clear();

      graphics.fillStyle(0x67e8f9, 1).fillRoundedRect(0, 0, 18, 5, 2);
      graphics.generateTexture("bolt", 18, 5).clear();
      graphics.fillStyle(0xffffff, 1).fillCircle(4, 4, 4);
      graphics.generateTexture("particle", 8, 8).clear();

      graphics.lineStyle(4, 0xffffff, 1).strokeCircle(32, 32, 27);
      graphics.generateTexture("ring", 64, 64).clear();
      graphics.fillStyle(0xffffff, 1).fillRoundedRect(1, 0, 3, 42, 2);
      graphics.generateTexture("streak", 5, 42).clear();

      for (let index = 0; index < 95; index += 1) {
        const size = Phaser.Math.Between(1, 3);
        graphics.fillStyle(index % 7 === 0 ? 0xa78bfa : 0x67e8f9, Phaser.Math.FloatBetween(0.2, 0.9));
        graphics.fillCircle(Phaser.Math.Between(0, 255), Phaser.Math.Between(0, 255), size);
      }
      graphics.generateTexture("stars", 256, 256).clear();

      for (let index = 0; index < 24; index += 1) {
        graphics.fillStyle(index % 3 === 0 ? 0xa78bfa : 0x67e8f9, Phaser.Math.FloatBetween(0.018, 0.055));
        graphics.fillCircle(Phaser.Math.Between(-20, 275), Phaser.Math.Between(-20, 275), Phaser.Math.Between(32, 74));
      }
      graphics.generateTexture("mist", 256, 256).destroy();
    }

    private hudStyle(size: number, color = "#f8fafc"): Phaser.Types.GameObjects.Text.TextStyle {
      return { fontFamily: "ui-monospace, SFMono-Regular, Menlo, monospace", fontSize: `${size}px`, color, stroke: "#020617", strokeThickness: 4 };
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
